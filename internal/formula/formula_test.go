package formula

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/targets"
)

func target(t *testing.T, bits int, src string) targets.Function {
	t.Helper()
	src = "package p\n" + src
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	arch := "amd64"
	if bits == 32 {
		arch = "386"
	}
	cfg := types.Config{Sizes: types.SizesFor("gc", arch)}
	info := &types.Info{Selections: make(map[*ast.SelectorExpr]*types.Selection), Types: make(map[ast.Expr]types.TypeAndValue), Uses: make(map[*ast.Ident]types.Object), Defs: make(map[*ast.Ident]types.Object)}
	if _, err := cfg.Check("p", fset, []*ast.File{file}, info); err != nil {
		t.Fatal(err)
	}
	p := loader.Package{Path: "p", Files: []loader.File{{Name: "p.go", Source: []byte(src), AST: file}}, FileSet: fset, TypesInfo: info, TypesSizes: cfg.Sizes}
	report := targets.Collect(loader.Result{Build: loader.Build{IntBits: int(cfg.Sizes.Sizeof(types.Typ[types.Int]) * 8)}, Packages: []loader.Package{p}})
	f := report.Functions[0]
	if f.Status != targets.Ready {
		t.Fatalf("%v %v", f.Diagnostics, report.FileInvalid)
	}
	return f
}

func encode(t *testing.T, f targets.Function) *Encoder {
	t.Helper()
	e, err := New(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func solve(t *testing.T, script, want string) {
	t.Helper()
	path, err := exec.LookPath("z3")
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("real Z3 unavailable: ", err)
	} else if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "-in", "-smt2")
	// solver.Query selects the logic before writing the formula.
	script = "(set-logic QF_BV)\n" + script
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Join(strings.Fields(string(out)), " ") != want {
		t.Fatalf("want %s, got %s (%v)\n%s", want, out, err, script)
	}
}

// Check feasibility first, then search independently for each violation.
func check(t *testing.T, e *Encoder, input string, want ...bool) {
	t.Helper()
	stmts := e.fn.Decl.Body.List
	ret := stmts[len(stmts)-1].(*ast.ReturnStmt)
	if branch, ok := stmts[0].(*ast.IfStmt); ok {
		ret = branch.Body.List[0].(*ast.ReturnStmt)
	}
	bind, err := e.bindReturn(t.Context(), &bindings{}, ret.Results)
	if err != nil {
		t.Fatal(err)
	}
	script := e.Header + bind + "(assert " + input + ")(assert " + e.P + ")(check-sat)\n"
	expected := "sat"
	probe := func(term string, valid bool) {
		script += "(push 1)(assert (not " + term + "))(check-sat)(pop 1)\n"
		if valid {
			expected += " unsat"
		} else {
			expected += " sat"
		}
	}
	if branch, ok := stmts[0].(*ast.IfStmt); ok {
		for _, taken := range []bool{true, false} {
			g, err := e.Branch(t.Context(), branch.Cond, taken)
			if err != nil {
				t.Fatal(err)
			}
			probe(g, taken)
		}
	}
	if len(want) != len(e.fn.Goals) {
		t.Fatal("missing goal expectation")
	}
	for i, v := range want {
		q, err := e.Goal(t.Context(), i)
		if err != nil {
			t.Fatal(err)
		}
		probe(q, v)
	}
	solve(t, script, expected)
}

func TestOverflow(t *testing.T) {
	for _, bits := range []int{32, 64} {
		t.Run(fmt.Sprint(bits), func(t *testing.T) {
			max := uint64(1)<<(bits-1) - 1
			src := fmt.Sprintf(`//proof:requires x == %d
//proof:ensures r == x + 1
//proof:ensures r <= x
//proof:ensures x + 1 < x
//proof:ensures r == -%d
func F(x int)(r int){if x+1 < x {return x+1};return x}`, max, max+1)
			e := encode(t, target(t, bits, src))
			if e.Inputs[0].Bits != bits || e.Outputs[0].Bits != bits {
				t.Fatal(e.Inputs, e.Outputs[0])
			}
			check(t, e, "true", false, true, false, true)
			solve(t, e.Header+"(assert "+e.P+")(assert (distinct arg0 (_ bv"+fmt.Sprint(max)+" "+fmt.Sprint(bits)+")))(check-sat)", "unsat")
		})
	}
}

func TestMinAndChain(t *testing.T) {
	for _, bits := range []int{32, 64} {
		minMagnitude := uint64(1) << (bits - 1)
		huge := "1" + strings.Repeat("0", 600)
		src := fmt.Sprintf(`//proof:requires x < 0
//proof:requires x >= -%[1]d
//proof:ensures r == x
//proof:ensures -x == %[1]d
//proof:ensures r == -x
//proof:ensures x - 1 < x && x + x - x - 1 < x
//proof:ensures %[2]s > -x && %[2]s + x - 1 - %[2]s == x - 1
//proof:ensures -%[2]s >= x
func F(x int)(r int){if x-1 > x && (x+x-x-1) >= 0 {return -x};return 0}`, minMagnitude, huge)
		e := encode(t, target(t, bits, src))
		check(t, e, fmt.Sprintf("(= arg0 (_ bv%d %d))", minMagnitude, bits), true, true, false, true, true, false)
		solve(t, e.Header+"(assert "+e.P+")(assert (= arg0 (_ bv0 "+fmt.Sprint(bits)+")))(check-sat)", "unsat")
	}
}

func TestTypedConstants(t *testing.T) {
	for _, bits := range []int{32, 64} {
		f := target(t, bits, `//proof:ensures r == x - 1
//proof:ensures r != 0
func F(x int)(r int){
 if 18446744073709551616 > 0 {
 return x + (18446744073709551616 - 18446744073709551617)
 }
 return 1
}`)
		e := encode(t, f)
		if e.P != "true" {
			t.Fatal(e.P)
		}
		check(t, e, fmt.Sprintf("(= arg0 (_ bv1 %d))", bits), true, false)
	}
}

func TestBooleansAndNames(t *testing.T) {
	f := target(t, 64, `//proof:ensures out != true
//proof:ensures out == (!true && λ <= 0 || false)
//proof:ensures out != (!true && λ <= 0 || false)
func F(true bool, λ int)(out bool){
 if (λ == 0) != (λ != 0) {
 return !true && λ <= 0 || false
 }
 return true
}`)
	e := encode(t, f)
	if strings.Contains(e.Header, "λ") || e.Inputs[0] != (Symbol{"arg0", 0, types.Bool}) || e.Outputs[0] != (Symbol{"out", 0, types.Bool}) {
		t.Fatal(e.Header)
	}
	check(t, e, "(= arg1 (_ bv0 64))", true, true, false)
	check(t, e, "(= arg1 (_ bv1 64))", false, true, false)
}

func TestSmallWidth(t *testing.T) {
	f := target(t, 32, `//proof:ensures r == x + 1
//proof:ensures r <= x
func F(x int)(r int){return x+1}`)
	e, err := newEncoder(t.Context(), f, 4, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 16; i++ {
		t.Run(fmt.Sprint(i), func(t *testing.T) { check(t, e, fmt.Sprintf("(= arg0 (_ bv%d 4))", i), i != 7, i == 7) })
	}
	f.IntBits = 4
	if _, err := New(t.Context(), f); err == nil {
		t.Fatal("production accepted model width")
	}
}

func TestCancellationAndSorts(t *testing.T) {
	f := target(t, 64, `//proof:ensures r == x + 1
func F(x int)(r int){return x+1}`)
	e := encode(t, f)
	x := f.Decl.Body.List[0].(*ast.ReturnStmt).Results[0]
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(ctx, f); err != context.Canceled {
		t.Fatal(err)
	}
	if s, err := e.Goal(ctx, 0); s != "" || err != context.Canceled {
		t.Fatal(s, err)
	}
	if s, err := e.bindReturn(ctx, &bindings{}, []ast.Expr{x}); s != "" || err != context.Canceled {
		t.Fatal(s, err)
	}
	if s, err := e.Branch(ctx, x, true); s != "" || err != context.Canceled {
		t.Fatal(s, err)
	}
	if _, err := e.Branch(t.Context(), x, true); err == nil {
		t.Fatal("integer branch")
	}
	if _, err := e.bindReturn(t.Context(), &bindings{}, []ast.Expr{f.Goals[0].Checked.Expr}); err == nil {
		t.Fatal("foreign AST")
	}
	if _, err := e.Goal(t.Context(), 1); err == nil {
		t.Fatal("missing goal")
	}
	f.Status = targets.Invalid
	if _, err := New(t.Context(), f); err == nil {
		t.Fatal("invalid target")
	}
}

func TestSignedOrdering(t *testing.T) {
	for _, bits := range []int{32, 64} {
		minMagnitude := uint64(1) << (bits - 1)
		f := target(t, bits, fmt.Sprintf(`//proof:requires x == -%[1]d
//proof:ensures x < 0 && x <= 0 && 0 > x && 0 >= x
//proof:ensures x > 0 || x >= 0 || 0 < x || 0 <= x
//proof:ensures r == x && r <= x && x >= r
//proof:ensures r < x || x > r
func F(x int)(r int){
 if x < 0 && x <= 0 && 0 > x && 0 >= x && x <= x && x >= x && !(x < x || x > x) {
 return -%[1]d
 }
 return 0
}`, minMagnitude))
		check(t, encode(t, f), "true", true, false, true, false)
	}
}

func TestHeaderOnlyDeclaresInputs(t *testing.T) {
	e := encode(t, target(t, 32, `//proof:ensures r == x
func F(x int, b bool) (r int) { return x }`))
	const want = "(declare-const arg0 (_ BitVec 32))\n(declare-const arg1 Bool)\n"
	if e.Header != want {
		t.Fatalf("solver query header = %q, want %q", e.Header, want)
	}
}

func TestPathSize(t *testing.T) {
	const n = 256
	f := target(t, 64, "//proof:ensures r == 0\nfunc Double(x int)(r int){"+strings.Repeat("x=x+x;", n)+"if x<0 {return x};return}")
	for _, newEncoder := range []func(context.Context, targets.Function) (*Encoder, error){New, NewLinear} {
		e, err := newEncoder(t.Context(), f)
		if err != nil {
			t.Fatal(err)
		}
		err = paths.Walk(t.Context(), f, func(p paths.Path) error {
			canceled, cancel := context.WithCancel(t.Context())
			cancel()
			if _, _, err := e.Path(canceled, p); err != context.Canceled {
				t.Fatal(err)
			}
			g, b, err := e.Path(t.Context(), p)
			if err != nil {
				return err
			}
			if len(g)+len(b) > n*400 || strings.Count(g, "(let ") != n || strings.Count(b, "(let ") != n {
				t.Fatalf("guard %d bind %d", len(g), len(b))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
