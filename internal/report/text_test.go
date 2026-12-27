package report

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
	"github.com/iishabakaev/goproof/internal/witness"
)

func collect(t *testing.T, files map[string]string) targets.Report {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.org/sample\ngo 1.26.0\n"
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOFLAGS=", "GOOS=linux", "GOARCH=386", "CGO_ENABLED=0", "GOWORK=off"), Tags: []string{"z", "a"}}
	r := targets.Collect(loader.Load(t.Context(), cfg, "./..."))
	if r.Incomplete() {
		t.Fatalf("%+v", r)
	}
	return r
}

func contains(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("missing %q in:\n%s", part, text)
		}
	}
}

var run = Run{GoProofVersion: "dev", Solver: "z3", Parameters: []string{"-in", "-smt2"}, Budget: time.Second}

func TestTextAllocate(t *testing.T) {
	const file = "examples/allocate/allocate.go"
	data, err := os.ReadFile("../../" + file)
	if err != nil {
		t.Fatal(err)
	}
	in := collect(t, map[string]string{file: strings.Replace(string(data), "return used\n", "return used + amount\n", 1)})
	f := in.Functions[0]
	stmt := f.Decl.Body.List[0].(*ast.IfStmt)
	n := concrete.Integer
	c := witness.Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{n(8), n(10), n(5)}, Results: []concrete.Value{n(13)},
		Path: paths.Path{Steps: []ast.Stmt{stmt}, Branches: []paths.Branch{{Cond: stmt.Cond, Taken: true}}, Return: stmt.Body.List[0].(*ast.ReturnStmt)}}
	got := witness.Check(t.Context(), f, c, witness.Exact)
	if got.Status != witness.Violated {
		t.Fatal(got.Reason)
	}
	r := verify.Result{Function: f, Version: "4.15.0", Parameters: []string{"-in", "-smt2"}, Budget: time.Second,
		StopReason: fmt.Errorf("verification: %w", context.DeadlineExceeded)}
	for _, g := range f.Goals {
		r.Goals = append(r.Goals, verify.Goal{Condition: g, Status: verify.Unknown, Reason: r.StopReason})
	}
	r.Goals[0] = verify.Goal{Condition: f.Goals[0], Status: verify.Violated, Witnesses: []*witness.Witness{got.Witness}}
	r.Goals[2] = verify.Goal{Condition: f.Goals[2], Status: verify.Proven}
	s := Summarize(in, []verify.Result{r})
	text := Text(s, run)
	t.Log(text)
	contains(t, text, file+":14:3: Violated allocate.Allocate", file+":8:1: result <= limit",
		"used=8 limit=10 amount=5\n    amount > limit-used: true\n    result=13",
		"Unknown(timeout) allocate.Allocate ensures result >= used (open): verification: context deadline exceeded",
		"Proven allocate.Allocate ensures amount > limit-used || result == used+amount",
		"function allocate.Allocate: Violated open=2", "summary: Violated functions=1 open=2 incomplete=true",
		"solver=z3 version=4.15.0 parameters=[\"-in\" \"-smt2\"] budget/function=1s")
	s.Functions[0].Goals = slices.Clone(r.Goals)
	slices.Reverse(s.Functions[0].Goals)
	slices.Reverse(got.Witness.Inputs)
	if Text(s, run) != text || s.Functions[0].Goals[0].Key != f.Goals[3].Key || got.Witness.Inputs[0].Name != "amount" {
		t.Fatal("goal or input order changed")
	}
	s.Load.Errors = []error{errors.New("driver failure")}
	s = Summarize(targets.Report{Result: s.Load, Functions: in.Functions}, []verify.Result{r})
	contains(t, Text(s, run), "Error: driver failure", "result=13", "summary: Error functions=1 open=2 incomplete=true")
}

func TestTextPathIssues(t *testing.T) {
	in := collect(t, map[string]string{"pkg/f.go": `package flag
//line fake.go:30
//proof:ensures answer
func Flip(x bool) (answer bool) {
	if !x { return true }
	return false
}
`})
	f := in.Functions[0]
	body := f.Decl.Body.List
	stmt := body[0].(*ast.IfStmt)
	c := witness.Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{concrete.Boolean(true)}, Results: []concrete.Value{concrete.Boolean(false)},
		Path: paths.Path{Steps: []ast.Stmt{stmt}, Branches: []paths.Branch{{Cond: stmt.Cond, Taken: false}}, Return: body[1].(*ast.ReturnStmt)}}
	got := witness.Check(t.Context(), f, c, witness.Exact)
	if got.Status != witness.Violated {
		t.Fatal(got.Reason)
	}
	pos := f.Package.FileSet.PositionFor(stmt.Body.List[0].Pos(), false)
	issue := verify.PathIssue{ReturnPos: pos, Status: verify.Unknown, Reason: errors.New("undecided")}
	g := verify.Goal{Condition: f.Goals[0], Status: verify.Unknown, Reason: issue.Reason, Issues: []verify.PathIssue{issue}}
	r := verify.Result{Function: f, Goals: []verify.Goal{g}}
	text := Text(Summarize(in, []verify.Result{r}), run)
	contains(t, text, "Unknown flag.Flip ensures answer (open): undecided", "f.go:5:10: Unknown: undecided", "summary: Unknown functions=1 open=1 incomplete=false")
	r.Goals[0].Status, r.Goals[0].Reason = verify.Violated, nil
	r.Goals[0].Witnesses = []*witness.Witness{got.Witness}
	text = Text(Summarize(in, []verify.Result{r}), run)
	contains(t, text, "f.go:5:10: Unknown: undecided", "f.go:6:2: Violated flag.Flip", "f.go:3:1: answer",
		"x=true\n    !x: false\n    answer=false", "summary: Violated functions=1 open=0 incomplete=false")
}

func TestTextCompleteAndStopped(t *testing.T) {
	in := collect(t, map[string]string{"f.go": "package p\n//proof:ensures true\nfunc F() (r int) { return 0 }"})
	f := in.Functions[0]
	r := verify.Result{Function: f, Goals: []verify.Goal{{Condition: f.Goals[0], Status: verify.Proven}}}
	contains(t, Text(Summarize(in, []verify.Result{r}), run), "Proven p.F ensures true", "summary: Proven functions=1 open=0 incomplete=false")
	contains(t, Text(Summarize(in, nil), run), "f.go:2:1: Error p.F ensures true: missing result", "expected 1 goals, received 0", "incomplete=true")
	r = verify.Check(t.Context(), f, 0, nil)
	expired := run
	expired.Budget = 0
	contains(t, Text(Summarize(in, []verify.Result{r}), expired), "budget/function=0s", "Unknown(timeout) p.F ensures true (open): context deadline exceeded",
		"function p.F: Unknown(timeout) open=1", "summary: Unknown functions=1 open=1 incomplete=true")
}

func TestTextDiagnostics(t *testing.T) {
	in := collect(t, map[string]string{"folder/f.go": `package actual
//line virtual.go:100
//proof:ensures r == я
func Divide(я int) (r int) { return я / 2 }
//proof:ensures я == missing
func Bad(я int) (r int) { return я }
func Skip() {}
`})
	text := Text(Summarize(in, nil), run)
	contains(t, text, "f.go:4:41: Unknown actual.Divide: недопустимый бинарный оператор /",
		"Unknown actual.Divide ensures r == я (open): недопустимый бинарный оператор /",
		"f.go:5:23: Invalid actual.Bad: unknown name \"missing\"", "function actual.Skip: Skipped",
		"summary: Invalid functions=3 open=1 incomplete=false")
	if strings.Contains(text, "virtual.go") {
		t.Fatal(text)
	}
}

func TestTextNoQueries(t *testing.T) {
	in := collect(t, map[string]string{"a.go": "package p\nfunc Skip(){}"})
	s := Summarize(in, nil)
	text := Text(s, run)
	contains(t, text, "GoProof=dev Go="+in.Build.GoVersion+" GOOS=linux GOARCH=386 int=32 cgo=false GOFLAGS=\"\"",
		"tags=[\"a\" \"z\"] patterns=[\"./...\"]", "solver=z3 version=unavailable parameters=[\"-in\" \"-smt2\"] budget/function=1s",
		"file "+in.Packages[0].Selected[0], "summary: NoTargets functions=1 open=0 incomplete=false")
	known := run
	known.SolverVersion = "4.16"
	contains(t, Text(s, known), "solver=z3 version=4.16")
}

func TestTextOrder(t *testing.T) {
	in := collect(t, map[string]string{
		"b/a.go": "package b\nfunc B(){}",
		"a/z.go": "package p\nfunc A(){}",
		"a/a.go": "package p\nfunc Z(){}\nfunc Y(){}",
	})
	s := Summarize(in, nil)
	s.Load.Build.Patterns = []string{"./a", "./b"}
	s.Errors = []error{errors.New("first"), errors.New("second")}
	s.Load.Packages[1].Errors = []error{errors.New("bad package")}
	s.Status, s.Incomplete = Error, true
	want := Text(s, run)
	rest := want
	for _, part := range []string{"Error: first", "Error: second", "package example.org/sample/a", "function p.Z", "function p.Y", "function p.A", "package example.org/sample/b", "Error: bad package", "function b.B"} {
		var found bool
		_, rest, found = strings.Cut(rest, part)
		if !found {
			t.Fatalf("expected %q in order:\n%s", part, want)
		}
	}
	// Functions keep pointers into the original package slice.
	s.Load.Packages = slices.Clone(s.Load.Packages)
	slices.Reverse(s.Load.Packages)
	slices.Reverse(s.Load.Packages[1].Selected)
	slices.Reverse(s.Load.Build.Patterns)
	slices.Reverse(s.Functions)
	slices.Reverse(s.Errors)
	if got := Text(s, run); got != want {
		t.Fatalf("reordered:\n%s\nwant:\n%s", got, want)
	}
	if s.Functions[0].Function.Decl.Name.Name != "B" || !strings.HasSuffix(s.Load.Packages[1].Selected[0], "z.go") ||
		s.Load.Build.Patterns[0] != "./b" || s.Load.Build.Tags[0] != "z" || s.Errors[0].Error() != "second" {
		t.Fatal("mutated input")
	}
}
