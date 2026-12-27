package analyzer

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
)

func check(t testing.TB, a *analysis.Analyzer, src string, want ...string) {
	t.Helper()
	if err := analysis.Validate([]*analysis.Analyzer{a}); err != nil || a.Name != "goproof" {
		t.Fatalf("analyzer %q: %v", a.Name, err)
	}
	fs := token.NewFileSet()
	fs.AddFile("other.go", -1, 200) // positions are not raw byte offsets
	tree, err := parser.ParseFile(fs, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	pass := &analysis.Pass{
		Analyzer: a, Fset: fs, Files: []*ast.File{tree}, TypesSizes: types.SizesFor("gc", "amd64"),
		TypesInfo: &types.Info{
			Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object),
			Types: make(map[ast.Expr]types.TypeAndValue), Selections: make(map[*ast.SelectorExpr]*types.Selection),
		},
		ReadFile: func(name string) ([]byte, error) {
			if name != "p.go" {
				return nil, os.ErrNotExist
			}
			return []byte(src), nil
		},
	}
	cfg := types.Config{Sizes: pass.TypesSizes}
	pass.Pkg, err = cfg.Check("example.org/p", fs, pass.Files, pass.TypesInfo)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	pass.Report = func(d analysis.Diagnostic) {
		if len(d.Related) != 0 || strings.ContainsAny(d.Message, "\r\n") {
			t.Errorf("expected a standalone, single-line diagnostic: %+v", d)
		}
		got = append(got, fs.PositionFor(d.Pos, false).String()+": "+d.Message)
	}
	if result, err := a.Run(pass); err != nil || result != nil {
		t.Fatalf("Run = %v, %v", result, err)
	}
	slices.Sort(got)
	slices.Sort(want)
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i, prefix := range want {
		if !strings.HasPrefix(got[i], prefix) {
			t.Errorf("got %q, want prefix %q", got[i], prefix)
		}
	}
}

// BenchmarkAllocate includes parsing and type checking the in-memory file,
// the full analyzer pass and real Z3, with a fresh analyzer per iteration.
func BenchmarkAllocate(b *testing.B) {
	if _, err := exec.LookPath("z3"); err != nil {
		b.Skip(err)
	}
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		b.Fatal(err)
	}
	body := strings.TrimPrefix(string(data), "package allocate\n")
	for _, count := range []int{1, 10, 100} {
		b.Run(fmt.Sprintf("functions=%d", count), func(b *testing.B) {
			var src strings.Builder
			src.WriteString("package allocate\n")
			for i := range count {
				src.WriteString(strings.ReplaceAll(body, "Allocate", fmt.Sprintf("Allocate%d", i)))
			}
			for b.Loop() {
				check(b, New(30*time.Second, nil), src.String())
			}
		})
	}
}

// BenchmarkEdit keeps one analyzer alive while rebuilding the typed file.
// Each function has a different precondition, so a cold pass must solve all
// of them. Every contract edit needs a previously unseen proof.
func BenchmarkEdit(b *testing.B) {
	if _, err := exec.LookPath("z3"); err != nil {
		b.Skip(err)
	}
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		b.Fatal(err)
	}
	body := strings.TrimPrefix(string(data), "package allocate\n")
	for _, count := range []int{1, 10, 100} {
		var others strings.Builder
		for i := 1; i < count; i++ {
			fn := strings.ReplaceAll(body, "Allocate", fmt.Sprintf("Allocate%d", i))
			others.WriteString(strings.Replace(fn, "amount >= 0", fmt.Sprintf("amount >= %d", i), 1))
		}
		for _, mode := range []string{"cold", "contract", "unrelated"} {
			b.Run(fmt.Sprintf("functions=%d/%s", count, mode), func(b *testing.B) {
				a := New(30*time.Second, nil)
				src := string(data) + others.String()
				check(b, a, src)
				i := count
				for b.Loop() {
					i++
					code := src
					switch mode {
					case "cold":
						a = New(30*time.Second, nil)
					case "contract":
						code = strings.Replace(src, "amount >= 0", fmt.Sprintf("amount >= %d", i), 1)
					case "unrelated":
						code += fmt.Sprintf("\nfunc Plain() int { return %d }\n", i)
					}
					check(b, a, code)
				}
			})
		}
	}
}

const identity = "//proof:ensures r == x\nfunc F(x bool) (r bool) { return x }\n"

func TestPhysicalLocations(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	const src = "package p\n//line virtual.go:100\n"
	check(t, New(time.Second, nil), src+strings.Replace(identity, "ensures", "enures", 1),
		"p.go:3:1: Invalid p.F: неизвестное ключевое слово, ожидается requires, ensures или safe (p.go:3:1)")
	check(t, New(time.Second, nil), src+strings.Replace(identity, "return x", "return id(x)", 1)+"func id(x bool) bool { return x }",
		"p.go:4:34: Unknown p.F: вызовы и преобразования не поддерживаются (p.go:4:34)")
}

func TestWithoutZ3(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name, body string
		budget     time.Duration
		want       []string
	}{
		{"NoTargets", "const X = 0", time.Second, nil},
		{"Skipped", "func F() {}", time.Second, nil},
		{"orphan", "//proof:ensures true\n\nfunc F() {}", time.Second,
			[]string{"p.go:3:1: Invalid: директива должна находиться"}},
		{"missing ensures", "//proof:requires x\nfunc F(x bool) {}", time.Second,
			[]string{"p.go:3:1: Invalid p.F: нужно хотя бы одно ensures или safe"}},
		{"invalid token", "//proof:ensures я == bad\nfunc F(я int) (r int) { return я }", time.Second,
			[]string{"p.go:3:23: Invalid p.F: unknown name \"bad\""}},
		{"unsupported", "//proof:ensures true\nfunc F() (r int) {\n\treturn 4 / 2\n}", time.Second,
			[]string{"p.go:5:11: Unknown p.F: недопустимый бинарный оператор /"}},
		{"zero budget", identity, 0,
			[]string{"p.go:3:1: Unknown(timeout) p.F ensures r == x: context deadline exceeded"}},
		{"missing solver", identity, time.Second,
			[]string{"p.go:4:1: Error p.F: preconditions: z3:"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, New(tc.budget, nil), "package p\n//line virtual.go:90:1\n"+tc.body, tc.want...)
		})
	}
}

func TestIncompletePass(t *testing.T) {
	result, err := New(time.Second, nil).Run(&analysis.Pass{})
	if result != nil || err == nil || !strings.Contains(err.Error(), "incomplete typed package") {
		t.Fatalf("Run = %v, %v", result, err)
	}
}

func model(x, r bool) solver.Result {
	return solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
		"arg0": {Bool: x}, "out": {Bool: r},
	}}
}

func TestDiagnostics(t *testing.T) {
	sat := solver.Result{Status: solver.Sat}
	closed := solver.Result{Status: solver.Unsat}
	open := solver.Result{Status: solver.Unknown, Reason: "resource limit"}
	const body = `func F(x bool) (r bool) {
	if x { return true }
	return false
}
`
	const violation = "p.go:2:1: Violated p.F false x=true (x)=true r=true ensures p.go:2:1 return p.go:4:9"
	for _, tc := range []struct {
		name, src string
		replies   []solver.Result
		want      []string
	}{
		{"Proven and Skipped", identity + "func Skip() {}",
			[]solver.Result{sat, closed, closed}, nil},
		{"unsupported signature next to proven", `type T interface { Read() int }
//line virtual.go:90
//proof:ensures r == 1
//proof:ensures r > 0
func G(я T) (r int) {
	return я.Read()
}
` + identity, []solver.Result{sat, closed, closed}, []string{
			"p.go:6:11: Unknown p.G: нужны int, bool, string, определённые на них типы, структуры, указатели или срезы поддерживаемых значений на входе (p.go:6:11)",
			"p.go:7:12: Unknown p.G: вызов Read не поддерживается. Проверка типов контракта пропущена (p.go:7:12)",
		}},
		{"contradiction", "//proof:requires x\n//proof:requires !x\n" + identity,
			[]solver.Result{closed}, []string{"p.go:2:1: Invalid p.F: unsatisfiable preconditions"}},
		{"unknown preconditions", identity, []solver.Result{open},
			[]string{"p.go:2:1: Unknown p.F ensures r == x: preconditions: resource limit"}},
		{"false witness", identity, []solver.Result{sat, closed, model(true, false)},
			[]string{"p.go:3:1: Error p.F: claimed result"}},
		{"one report for two witnesses", "//proof:ensures false\n" + body,
			[]solver.Result{sat, closed, model(true, true), model(false, false)}, []string{violation}},
		{"virtual address", "//line virtual.go:100\n//proof:ensures false\n" + body,
			[]solver.Result{sat, closed, model(true, true), model(false, false)},
			[]string{"p.go:3:1: Violated p.F false x=true (x)=true r=true ensures p.go:3:1 return p.go:5:9"}},
		{"two goals at one return", "//proof:ensures !x\n//proof:ensures !r\n" + body,
			[]solver.Result{sat, closed, model(true, true), closed, model(true, true), closed},
			[]string{"p.go:2:1: Violated p.F !x x=true (x)=true r=true ensures p.go:2:1 return p.go:5:9",
				"p.go:3:1: Violated p.F !r x=true (x)=true r=true ensures p.go:3:1 return p.go:5:9"}},
		{"failed replay on another path", "//proof:ensures false\n" + body,
			[]solver.Result{sat, closed, model(true, true), model(false, true)},
			[]string{violation, "p.go:3:1: Error p.F: claimed result"}},
		{"open goal and solver failure", "//proof:ensures x\n//proof:ensures r == x\n//proof:ensures true\n" + body,
			[]solver.Result{sat, closed, closed, model(false, false), open, closed, {Status: solver.Error}},
			[]string{"p.go:2:1: Violated p.F x x=false (x)=false r=false ensures p.go:2:1 return p.go:7:2",
				"p.go:3:1: Unknown p.F ensures r == x: resource limit", "p.go:5:1: Error p.F: violation: broken protocol"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
				if i >= len(tc.replies) {
					t.Fatalf("unexpected query %s", q.Kind)
				}
				answer := tc.replies[i]
				i++
				if answer.Status == solver.Error {
					return answer, errors.New("broken protocol")
				}
				return answer, nil
			}
			check(t, New(time.Second, solve), "package p\n"+tc.src, tc.want...)
			if i != len(tc.replies) {
				t.Errorf("got %d queries, want %d", i, len(tc.replies))
			}
		})
	}
}

func TestFunctionBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Three queries fit. The fourth times out, and F gets a fresh budget.
		solve := func(ctx context.Context, q proof.Query) (solver.Result, error) {
			select {
			case <-ctx.Done():
				return solver.Result{}, ctx.Err()
			case <-time.After(time.Second):
			}
			if q.Kind == proof.Preconditions {
				return solver.Result{Status: solver.Sat}, nil
			}
			if q.Goal.Function == "G" {
				return model(true, true), nil
			}
			return solver.Result{Status: solver.Unsat}, nil
		}
		a := New(3500*time.Millisecond, solve)
		check(t, a, `package p
//proof:ensures !r
//proof:ensures r == x
func G(x bool) (r bool) { return x }
`+identity,
			"p.go:2:1: Violated p.G !r x=true r=true ensures p.go:2:1 return p.go:4:27",
			"p.go:3:1: Unknown(timeout) p.G ensures r == x: context deadline exceeded")

		// With one refuted goal the deadline on its second path still matters.
		check(t, a, `package p
//proof:ensures !r
func G(x bool) (r bool) {
	if x { return true }
	return false
}`,
			"p.go:2:1: Violated p.G !r x=true (x)=true r=true ensures p.go:2:1 return p.go:4:9",
			"p.go:3:1: Unknown(timeout) p.G: context deadline exceeded")
	})
}

func TestZ3Allocate(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	// Keep the physical line numbers and force the same witness on both goals.
	fixed := strings.NewReplacer(
		"\n\n", "\n//line virtual.go:100:1\n",
		"used >= 0", "used == 8", "limit >= used", "limit == 10", "amount >= 0", "amount == 5",
	).Replace(string(src))
	broken := strings.Replace(fixed, "return used\n", "return used + amount\n", 1)
	a := New(30*time.Second, nil)
	check(t, a, string(src))
	check(t, a, broken,
		"p.go:8:1: Violated allocate.Allocate result <= limit used=8 limit=10 amount=5 (amount > limit-used)=true result=13 ensures p.go:8:1 return p.go:14:3",
		"p.go:11:1: Violated allocate.Allocate amount <= limit-used || result == used used=8 limit=10 amount=5 (amount > limit-used)=true result=13 ensures p.go:11:1 return p.go:14:3")
	check(t, a, fixed)
}

func TestConstantChangesAcrossPasses(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, decl, goal, body string }{
		{"contract", "flag", "r == flag", "!false"},
		{"body", "flag", "r", "flag"},
		{"shadow true", "true", "r == true", "!false"},
		{"shadow false", "false", "r != false", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(10*time.Second, nil)
			source := func(value string) string {
				return "package p\nconst " + tc.decl + " = " + value + "\n//proof:ensures " + tc.goal + "\nfunc F()(r bool){return " + tc.body + "}"
			}
			good, bad := "1==1", "1==2"
			if tc.decl == "false" {
				good, bad = bad, good
			}
			check(t, a, source(good))
			check(t, a, source(bad), "p.go:3:1: Violated p.F")
			check(t, a, source(good))
		})
	}
}

func TestLocalDependenciesAcrossPasses(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	const body = `
//proof:ensures r == 1
func Field()(r int){p:=T{1,2}; return p.A}
//proof:ensures r == 1
func Const()(r int){n:=limit; return n}
`
	a := New(10*time.Second, nil)
	good := "package p\ntype T struct{A,B int}\nconst limit=1" + body
	bad := "package p\ntype T struct{B,A int}\nconst limit=2" + body
	check(t, a, good)
	check(t, a, bad, "p.go:4:1: Violated p.Field r == 1 r=2", "p.go:6:1: Violated p.Const r == 1 r=2")
	check(t, a, good)
}

func TestReadTypeCache(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	a := New(10*time.Second, nil)
	const value = `package p
type Box struct{ N int }
type Request struct{ Box Box }
//proof:safe
func F(p Request)(n int){return p.Box.N}
`
	check(t, a, value)
	check(t, a, strings.Replace(value, "Box Box", "Box *Box", 1), "p.go:4:1: Violated p.F safe p={Box: nil}")
	check(t, a, value)
	const shadow = `package p
//proof:ensures n==7
func len(s []int)(n int){return 7}
//proof:ensures n==7
func F(s []int)(n int){return len(s)}
`
	check(t, a, shadow)
	check(t, a, strings.Replace(shadow, "//proof:ensures n==7\nfunc F", "//proof:ensures n==len(s)\nfunc F", 1), "p.go:4:20: Invalid p.F: expected built-in len")
	check(t, a, "package p\n//proof:ensures r==(nil>len)\nfunc F(nil,len int)(r bool){return nil>len}")
}

func TestLocalSliceAcrossPasses(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	a := New(10*time.Second, nil)
	const src = `package p
const delta=1
//proof:ensures r==2
func F()(r int){
 a:=make([]int,2)
 for j:=range a {a[j]=delta+j}
 return a[1]
}
`
	check(t, a, src)
	check(t, a, strings.Replace(src, "delta=1", "delta=2", 1), "p.go:3:1: Violated p.F r==2 r=3")
	check(t, a, strings.Replace(src, "delta+j", "delta", 1), "p.go:3:1: Violated p.F r==2 r=1")
	check(t, a, strings.Replace(src, "a[j]", "a[j+1]", 1), "p.go:3:1: Violated p.F r==2 ensures p.go:3:1 body at p.go:6:19: iteration 1: index 2 out of bounds for length 2")
	check(t, a, strings.Replace(src, "int,2", "int,600000000", 1), "p.go:5:5: Unknown p.F")
	check(t, a, strings.Replace(src, "range a", "0;j<len(a);j++", 1))
	check(t, a, src)
}
