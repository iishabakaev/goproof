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

	"github.com/iishabakaev/goproof/internal/solver"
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
		ret := must(e.Return(ctx, stmt.(*ast.ReturnStmt).Results[0]))
		return strings.ReplaceAll(ret, e.Output.Name, name)
	}
	// The guards are observed separately, even when both returns agree.
	header := e.Header + bind(branch.Body.List[0], "outYes") + bind(stmts[1], "outNo") +
		e.Output.declaration(e.linear) + fmt.Sprintf("(assert (= %s (ite %s outYes outNo)))\n", e.Output.Name, yes)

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
		probe("return", term{e.Output.Name, e.Output.Bits}, row.Result)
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
