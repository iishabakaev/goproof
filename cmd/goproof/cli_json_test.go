package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// Read only the public fields used below. In particular, decoding int values
// into strings rejects JSON numbers before any floating-point conversion.
type cliPos struct {
	File       string
	Line, Byte int
}

type cliInput struct{ Name, Value string }
type cliWitness struct {
	Inputs   []cliInput
	Branches []struct {
		Expr  string
		Pos   cliPos
		Taken bool
	}
	ReturnPos cliPos
	Result    string
}

type cliCondition struct {
	Expr, Status string
	Pos          cliPos
	Witnesses    []cliWitness
}

type cliDiagnostic struct{ Message string }
type cliFunction struct {
	Name, Status    string
	Pos             cliPos
	Requires, Goals []cliCondition
	Diagnostics     []cliDiagnostic
}

type cliDocument struct {
	Schema          int
	GoProof, Status string
	Incomplete      *bool
	Build           struct {
		Go, GOOS, GOARCH string
		IntBits          int
	}
	Solver struct {
		Budget  string
		Version *string
	}
	Counts struct {
		Functions, Annotated, Skipped, Goals, Open *int
		ByStatus                                   map[string]int
	}
	Packages []struct {
		Path        string
		Files       []string
		Functions   []cliFunction
		Diagnostics []cliDiagnostic
	}
}

type jsonTarget struct {
	arch string
	bits int
	max  int64
}

type jsonScenario struct {
	name, source, status string
	code                 int
	functions            string
	reason               string
}

func TestCLIJSON(t *testing.T) {
	selectionZ3(t)
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	bin := buildCLI(t)
	for _, target := range []jsonTarget{
		{"386", 32, math.MaxInt32}, {"amd64", 64, math.MaxInt64},
	} {
		t.Run(target.arch, func(t *testing.T) {
			t.Setenv("GOOS", "linux")
			t.Setenv("GOARCH", target.arch)
			t.Setenv("GOENV", "off")

			const (
				plain    = "func Plain() {}\n"
				inc      = "//proof:ensures r == x + 1\nfunc Inc(x int) (r int) { return x + 1 }\n"
				proven   = "//proof:ensures r == x\nfunc Same(x int) (r int) { return x }\n"
				unknown  = "//proof:ensures r == x\nfunc Half(x int) (r int) { return x / 2 }\n"
				conflict = "//proof:requires x < 0\n//proof:requires x >= 0\n" + proven
			)
			sum := strings.Replace(string(data), allocateAlwaysSum.before, allocateAlwaysSum.after, 1)
			fixed := strings.NewReplacer("used >= 0", "used == 8", "limit >= used", "limit == 10", "amount >= 0", "amount == 5").Replace(sum)
			for _, tc := range []jsonScenario{
				{"original", string(data), "Proven", 0, "Allocate:Proven", ""},
				{"skipped", string(data) + "\n" + plain, "Proven", 0, "Allocate:Proven Plain:Skipped", ""},
				{"refusal", fixed, "Violated", 1, "Allocate:Violated", ""},
				{"free", sum, "Violated", 1, "Allocate:Violated", ""},
				{"overflow", inc, "Violated", 1, "Inc:Violated", ""},
				{"noTargets", plain, "NoTargets", 2, "Plain:Skipped", ""},
				{"timeout", proven, "Unknown", 2, "Same:Unknown", "context deadline exceeded"},
				{"conflict", conflict, "Invalid", 3, "Same:Invalid", "unsatisfiable preconditions"},
				{"missingZ3", proven, "Error", 3, "Same:Error", "preconditions: z3:"},
				{"loadError", "var _ = missingName\n", "Error", 3, "", "undefined: missingName"},
				{"unknownOverProven", unknown + proven, "Unknown", 2, "Half:Unknown Same:Proven", ""},
				{"violatedOverUnknown", inc + unknown + proven, "Violated", 1, "Inc:Violated Half:Unknown Same:Proven", ""},
				{"invalidOverViolated", inc + unknown + conflict, "Invalid", 3, "Inc:Violated Half:Unknown Same:Invalid", "unsatisfiable preconditions"},
				{"errorOverViolated", inc + unknown + proven, "Error", 3, "Inc:Violated Half:Unknown Same:Proven", "undefined: missingName"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					tc.check(t, bin, target)
				})
			}
		})
	}
}

func (tc jsonScenario) check(t *testing.T, bin string, target jsonTarget) {
	dir := tempModule(t)
	source := tc.source
	if !strings.HasPrefix(source, "package ") {
		source = "package allocate\n" + source
	}
	writeSource(t, dir, "allocate.go", source)
	file := filepath.Join(dir, "allocate.go")
	budget := "30s"
	var args []string
	if tc.name == "timeout" {
		args = []string{"-timeout=0"}
		budget = "0s"
	}
	if tc.name == "missingZ3" {
		t.Setenv("PATH", filepath.Join(runtime.GOROOT(), "bin"))
	}
	if tc.name == "errorOverViolated" {
		broken := filepath.Join(dir, "broken")
		if err := os.Mkdir(broken, 0700); err != nil {
			t.Fatal(err)
		}
		writeSource(t, broken, "bad.go", "package broken\nvar _ = missingName\n")
		args = []string{"./..."}
	}
	run := func(args ...string) string {
		t.Helper()
		out, stderr, code := runCLI(t, bin, dir, nil, args...)
		if code != tc.code || stderr != "" {
			t.Fatalf("%v: exit %d, want %d, stderr %q\n%s", args, code, tc.code, stderr, out)
		}
		return out
	}
	out := run(args...)
	raw := run(append([]string{"-json"}, args...)...)
	tc.checkReports(t, target, file, budget, out, raw)
}

func (tc jsonScenario) checkReports(t *testing.T, target jsonTarget, file, budget, out, raw string) {
	var doc cliDocument
	if err := json.Unmarshal([]byte(raw), &doc); err != nil || !utf8.ValidString(raw) || !strings.HasSuffix(raw, "\n") {
		t.Fatalf("expected one JSON document and LF: %v\n%s", err, raw)
	}
	incomplete := tc.status == "Error" || tc.name == "timeout"
	packages := 1
	if tc.name == "errorOverViolated" {
		packages = 2
	}
	if doc.Schema != 1 || doc.Status != tc.status || doc.Incomplete == nil || *doc.Incomplete != incomplete ||
		doc.Build.GOOS != "linux" || doc.Build.GOARCH != target.arch || doc.Build.IntBits != target.bits || doc.Solver.Budget != budget ||
		doc.GoProof == "" || doc.Build.Go == "" || len(doc.Packages) != packages {
		t.Fatalf("unexpected report: %s", raw)
	}
	pkg := doc.Packages[0]
	functions := strings.Fields(tc.functions)
	if pkg.Path != "example.org/test" || len(pkg.Functions) != len(functions) || len(pkg.Files) != 1 || filepath.Base(pkg.Files[0]) != "allocate.go" {
		t.Fatalf("unexpected package: %+v", pkg)
	}
	version := "unavailable"
	if doc.Solver.Version != nil {
		version = *doc.Solver.Version
	}
	queried := tc.name != "timeout" && tc.name != "noTargets" && tc.name != "loadError" && tc.name != "missingZ3"
	if (doc.Solver.Version != nil) != queried {
		t.Fatalf("unexpected solver version %q", version)
	}
	requireFailureText(t, out, fmt.Sprintf("GoProof=%s Go=%s GOOS=linux GOARCH=%s int=%d cgo=false", doc.GoProof, doc.Build.Go, target.arch, target.bits),
		"solver=z3 version="+version+" parameters=[\"-in\" \"-smt2\"] budget/function="+budget+"\n", "file "+file+"\n")
	textStatus := func(status string) string {
		if tc.name == "timeout" && status == "Unknown" {
			return "Unknown(timeout)"
		}
		return status
	}
	diagnostics := pkg.Diagnostics
	if packages == 2 {
		broken := doc.Packages[1]
		if broken.Path != "example.org/test/broken" || len(broken.Functions) != 0 {
			t.Fatalf("unexpected broken package: %+v", broken)
		}
		diagnostics = append(diagnostics, broken.Diagnostics...)
	}
	byStatus := map[string]int{"Proven": 0, "Violated": 0, "Unknown": 0, "Invalid": 0, "Error": 0}
	skipped, goals := 0, 0
	for i, want := range functions {
		f := pkg.Functions[i]
		diagnostics = append(diagnostics, f.Diagnostics...)
		if f.Name+":"+f.Status != want || f.Pos.File != "allocate.go" || f.Pos.Byte != 1 || f.Pos.Line < 1 {
			t.Fatalf("want %s, got %+v", want, f)
		}
		open := 0
		switch f.Name {
		case "Allocate":
			checkJSONAllocate(t, f, file, out, target.max, tc.name == "refusal")
		case "Plain":
			skipped++
			if len(f.Goals)+len(f.Requires) != 0 {
				t.Fatalf("unexpected contract: %+v", f)
			}
		default:
			if len(f.Goals) != 1 || f.Goals[0].Pos.File != "allocate.go" || f.Goals[0].Expr == "" || f.Goals[0].Status != f.Status {
				t.Fatalf("unexpected goals: %+v", f)
			}
			if f.Name == "Inc" {
				checkJSONOverflow(t, f.Goals[0], file, out, target.max)
			}
			if f.Status == "Unknown" {
				open = 1
			}
		}
		requireFailureText(t, out, fmt.Sprintf("%s:%d:1: function allocate.%s: %s open=%d\n", file, f.Pos.Line, f.Name, textStatus(f.Status), open))
		for _, g := range f.Goals {
			goals++
			byStatus[g.Status]++
			requireFailureText(t, out, fmt.Sprintf("%s:%d:%d: %s allocate.%s ensures %s", file, g.Pos.Line, g.Pos.Byte, textStatus(g.Status), f.Name, g.Expr))
		}
	}
	if tc.reason != "" {
		requireFailureText(t, out, tc.reason)
		if !slices.ContainsFunc(diagnostics, func(d cliDiagnostic) bool { return strings.Contains(d.Message, tc.reason) }) {
			t.Fatalf("missing %q: %s", tc.reason, raw)
		}
	}
	c := doc.Counts
	n := len(functions)
	open := byStatus["Unknown"]
	if c.Functions == nil || *c.Functions != n || c.Skipped == nil || *c.Skipped != skipped || c.Annotated == nil || *c.Annotated != n-skipped ||
		c.Goals == nil || *c.Goals != goals || c.Open == nil || *c.Open != open || !maps.Equal(c.ByStatus, byStatus) {
		t.Fatalf("wrong counts: %s", raw)
	}
	requireFailureText(t, out, fmt.Sprintf("summary: %s functions=%d open=%d incomplete=%t\n", tc.status, n, open, incomplete))
}

func checkJSONAllocate(t *testing.T, f cliFunction, file, out string, max int64, refusal bool) {
	t.Helper()
	requires := []string{"used >= 0", "limit >= used", "amount >= 0"}
	var fixed *allocateInput
	var violated []string
	if refusal {
		fixed = &allocateInput{8, 10, 5}
		requires = []string{"used == 8", "limit == 10", "amount == 5"}
		violated = []string{allocateUpper, allocateReject}
	} else if f.Status == "Violated" {
		violated = []string{allocateUpper, allocateLower, allocateReject}
	}
	if f.Pos.Line != 12 || len(f.Requires) != 3 || len(f.Goals) != 4 || strings.Count(out, " allocate.Allocate requires ") != 3 || strings.Count(out, " allocate.Allocate ensures ") != 4 || strings.Count(out, ": Violated allocate.Allocate\n") != len(violated) {
		t.Fatalf("unexpected Allocate: %+v\n%s", f, out)
	}
	for i, expr := range requires {
		r := f.Requires[i]
		if r.Expr != expr || r.Pos != (cliPos{"allocate.go", 5 + i, 1}) {
			t.Fatalf("requires %d: %+v", i, r)
		}
		requireFailureText(t, out, fmt.Sprintf("%s:%d:1: allocate.Allocate requires %s\n", file, 5+i, expr))
	}
	// Each run may choose different inputs. Replay both models independently.
	allocateAlwaysSum.checkAllocateGoals(t, max, file, out, fixed, violated)
	for i, expr := range allocateGoals {
		g := f.Goals[i]
		status, n := "Proven", 0
		if slices.Contains(violated, expr) {
			status, n = "Violated", 1
		}
		if g.Expr != expr || g.Pos != (cliPos{"allocate.go", 8 + i, 1}) || g.Status != status || g.Witnesses == nil || len(g.Witnesses) != n {
			t.Fatalf("goal %d: %+v", i, g)
		}
		for _, w := range g.Witnesses {
			if len(w.Inputs) != 3 || len(w.Branches) != 1 {
				t.Fatalf("invalid witness: %+v", w)
			}
			var in allocateInput
			for j, dst := range []*int64{&in.used, &in.limit, &in.amount} {
				input := w.Inputs[j]
				value, err := strconv.ParseInt(input.Value, 10, 64)
				if err != nil || strconv.FormatInt(value, 10) != input.Value || input.Name != []string{"used", "limit", "amount"}[j] {
					t.Fatalf("input %d: %+v", j, input)
				}
				*dst = value
			}
			guard, taken, _, result := allocateAlwaysSum.replay(t, max, expr, in, fixed)
			branch := w.Branches[0]
			if !taken || !branch.Taken || branch.Expr != guard || branch.Pos != (cliPos{"allocate.go", 13, 5}) || w.ReturnPos != (cliPos{"allocate.go", 14, 3}) || w.Result != strconv.FormatInt(result, 10) {
				t.Fatalf("%s: unexpected witness %+v", expr, w)
			}
		}
	}
}

func checkJSONOverflow(t *testing.T, g cliCondition, file, out string, max int64) {
	t.Helper()
	if g.Expr != "r == x + 1" || g.Pos != (cliPos{"allocate.go", 2, 1}) || len(g.Witnesses) != 1 {
		t.Fatalf("unexpected Inc goal: %+v", g)
	}
	w := g.Witnesses[0]
	if !slices.Equal(w.Inputs, []cliInput{{"x", strconv.FormatInt(max, 10)}}) || w.Branches == nil || len(w.Branches) != 0 || w.ReturnPos != (cliPos{"allocate.go", 3, 27}) || w.Result != strconv.FormatInt(-max-1, 10) {
		t.Fatalf("unexpected Inc witness: %+v", w)
	}
	requireFailureText(t, out, fmt.Sprintf("%s:3:27: Violated allocate.Inc\n    %s:2:1: r == x + 1\n    x=%d\n    r=%d\n", file, file, max, -max-1))
}
