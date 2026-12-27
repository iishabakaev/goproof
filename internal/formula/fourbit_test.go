package formula

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/types"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/testdata/fourbit"
)

func TestFourBit(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3: ", err)
	} else if err != nil {
		t.Fatal(err)
	}
	for _, ex := range fourbit.Examples(t) {
		t.Run(ex.Name, func(t *testing.T) {
			f := target(t, 32, ex.Source)
			for _, linear := range []bool{false, true} {
				e, err := newEncoder(t.Context(), f, 4, linear)
				if err != nil {
					t.Fatal(err)
				}
				// Every input has its own declarations. No precondition is
				// asserted and no model chooses the input.
				// Smaller batches keep the integer solver's independent
				// modular constraints inexpensive.
				batch := 128
				if linear {
					batch = 16
				}
				for rows := range slices.Chunk(ex.Rows, batch) {
					checkRows(t, e, rows)
				}
			}
			t.Logf("w=4 %s: %d inputs", ex.Name, len(ex.Rows))
		})
	}
}

func checkRows(t *testing.T, e *Encoder, rows []fourbit.Row) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	must := func(s string, err error) string {
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	stmts := e.fn.Decl.Body.List
	branch := stmts[0].(*ast.IfStmt)
	yes := must(e.Branch(ctx, branch.Cond, true))
	no := must(e.Branch(ctx, branch.Cond, false))
	bind := func(stmt ast.Stmt, name string) string {
		ret := must(e.bindReturn(ctx, &bindings{}, stmt.(*ast.ReturnStmt).Results))
		return strings.ReplaceAll(ret, e.Outputs[0].Name, name)
	}
	// The guards are observed separately, even when both returns agree.
	header := e.Header + bind(branch.Body.List[0], "outYes") + bind(stmts[1], "outNo") +
		e.Outputs[0].declaration(e.linear) + fmt.Sprintf("(assert (= %s (ite %s outYes outNo)))\n", e.Outputs[0].Name, yes)

	var script strings.Builder
	var variables []solver.Variable
	type check struct {
		inputs []any
		label  string
		want   any
	}
	var checks []check
	expressions := fourbit.Expressions(e.fn)
	terms := make([]term, len(expressions))
	for i, x := range expressions {
		v, err := e.expr(ctx, x.Node, x.Condition)
		if err != nil {
			t.Fatal(err)
		}
		terms[i] = v
	}
	for i, row := range rows {
		prefix := fmt.Sprintf("r%d_", i)
		rename := strings.NewReplacer("arg", prefix+"arg", "out", prefix+"out")
		script.WriteString(rename.Replace(header))
		for j, x := range row.Inputs {
			lit := fmt.Sprint(x)
			if n, ok := x.(int); ok {
				if e.linear {
					lit = integer(int64(n))
				} else {
					lit = fmt.Sprintf("(_ bv%d 4)", n&15)
				}
			}
			fmt.Fprintf(&script, "(assert (= %s%s %s))\n", prefix, e.Inputs[j].Name, lit)
		}
		probe := func(label string, v term, want any) {
			s := Symbol{Name: fmt.Sprintf("v%d", len(variables)), Bits: v.bits}
			script.WriteString(s.declaration(e.linear))
			fmt.Fprintf(&script, "(assert (= %s %s))\n", s.Name, rename.Replace(v.text))
			variables = append(variables, solver.Variable{Name: s.Name, Width: s.Bits})
			checks = append(checks, check{row.Inputs, label, want})
		}
		probe("if "+types.ExprString(branch.Cond), term{yes, 0}, row.Taken)
		probe("fallthrough", term{no, 0}, !row.Taken)
		probe("return", term{e.Outputs[0].Name, e.Outputs[0].Bits}, row.Result)
		probe("P", term{e.P, 0}, !slices.Contains(row.Requires, false))
		for j, c := range e.fn.Requires {
			probe(c.Directive.Text, term{must(e.condition(ctx, c.Checked)), 0}, row.Requires[j])
		}
		for j, c := range e.fn.Goals {
			probe(c.Directive.Text, term{must(e.Goal(ctx, j)), 0}, row.Goals[j])
		}
		for i, x := range expressions {
			probe(x.String(), terms[i], row.Want(x))
		}
	}
	var got solver.Result
	var err error
	if e.linear {
		err = solver.WithSession(ctx, "", func(s *solver.Session) {
			got, _ = s.Query(script.String(), variables) // WithSession returns query errors.
		})
	} else {
		got, err = solver.Query(ctx, script.String(), variables)
	}
	if err != nil || got.Status != solver.Sat {
		t.Fatalf("w=4 %s inputs %v..%v: want sat, got %s %s (%v)", e.fn.Decl.Name, rows[0].Inputs, rows[len(rows)-1].Inputs, got.Status, got.Reason, err)
	}
	for i, c := range checks {
		value := got.Values[variables[i].Name]
		if !fourbit.Equal(c.want, value.Int, value.Bool) {
			var actual any = value.Bool
			if value.Int != nil {
				actual = value.Int
			}
			t.Fatalf("w=4 %s%v %s: want %v, got %v", e.fn.Decl.Name, c.inputs, c.label, c.want, actual)
		}
	}
}

// Check every guard and every result leaf against an independent four-bit
// truth table. Both symbolic paths are total, even for inputs off that path.
func TestFourBitState(t *testing.T) {
	f := target(t, 32, `type T struct{N int; Sign bool}
//proof:ensures r.N == x+1 && old == x
func F(x int)(r T,old int){
 x,prev:=x+1,x
 if y:=x+x; y<0 {r.Sign=true; x=y}
 old,r.N=prev,x
 return
}`)
	checkFourBitState(t, f)
}

func TestFourBitCalls(t *testing.T) {
	f := target(t, 32, `type T struct{N int; Sign bool}
//proof:ensures r.N == x+1 && old == x
func F(x int)(r T,old int){
 x,prev:=next(x)
 if y:=twice(x); negative(y) {r.Sign=true; x=y}
 old,r.N=prev,identity(x)
 return
}
//proof:ensures true
func next(x int)(a,b int){ if x==0 {return 1,0}; b=x; a=x+1; return }
//proof:ensures true
func twice(x int)(r int){ if negative(x) {return x+x}; return x - -x }
//proof:ensures true
func negative(y int)(b bool){ if y>=0 {return};return true }
//proof:ensures true
func identity(n int)(x int){return n}
`)
	checkFourBitState(t, f)
}

func checkFourBitState(t *testing.T, f targets.Function) {
	t.Helper()
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, linear := range []bool{false, true} {
		e, err := newEncoder(ctx, f, 4, linear)
		if err != nil {
			t.Fatal(err)
		}
		number := func(v int) string {
			if linear {
				return integer(int64(v))
			}
			return fmt.Sprintf("(_ bv%d 4)", v&15)
		}
		var script strings.Builder
		var vars []solver.Variable
		var expected []any
		goal, err := e.Goal(ctx, 0)
		if err != nil {
			t.Fatal(err)
		}
		err = paths.Walk(ctx, f, func(p paths.Path) error {
			guard, bind, err := e.Path(ctx, p)
			if err != nil {
				return err
			}
			for x := -8; x < 8; x++ {
				prefix := fmt.Sprintf("p%d_", len(vars))
				rename := strings.NewReplacer("out", prefix+"out", "arg", prefix+"arg")
				script.WriteString(rename.Replace(e.Header + bind))
				fmt.Fprintf(&script, "(assert (= %sarg0 %s))\n", prefix, number(x))
				for _, test := range []struct{ name, expr string }{{"edge", guard}, {"goal", goal}} {
					fmt.Fprintf(&script, "(declare-const %s%s Bool)\n(assert (= %s%s %s))\n", prefix, test.name, prefix, test.name, rename.Replace(test.expr))
					vars = append(vars, solver.Variable{Name: prefix + test.name})
				}
				for _, s := range e.Outputs {
					vars = append(vars, solver.Variable{Name: prefix + s.Name, Width: s.Bits})
				}
				wrap := func(x int) int { return (x+8)&15 - 8 }
				a := wrap(x + 1)
				b := wrap(2 * a)
				taken := p.Branches[0].Taken
				if taken {
					a = b
				}
				expected = append(expected, (b < 0) == taken, a == x+1, a, taken, x)
			}
			return nil
		})
		if err != nil || len(vars) != 160 {
			t.Fatal(err, len(vars))
		}
		var got solver.Result
		if linear {
			err = solver.WithSession(ctx, "", func(s *solver.Session) { got, _ = s.Query(script.String(), vars) })
		} else {
			got, err = solver.Query(ctx, script.String(), vars)
		}
		if err != nil || got.Status != solver.Sat {
			t.Fatal(linear, err, got)
		}
		for i, s := range vars {
			v, ok := got.Values[s.Name]
			if !ok || !fourbit.Equal(expected[i], v.Int, v.Bool) {
				t.Fatalf("linear %t %s: got %+v want %v", linear, s.Name, v, expected[i])
			}
		}
	}
}
