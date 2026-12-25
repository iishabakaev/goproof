// Package fourbit supplies the same independent expectations to the concrete
// and formula tests. Neither package needs to export its model-width entry point.
package fourbit

import (
	"go/ast"
	"go/types"
	"math/big"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/targets"
)

type Example struct {
	Name, Source string
	Rows         []Row
}

// All examples have one if with an early return and a final return.
type Row struct {
	Inputs          []any
	Taken           bool
	Result          any
	Requires, Goals []bool
	// Intermediate values, including those on untaken branches.
	Body, Contract map[string]any
}

type Expression struct {
	Node      ast.Expr
	Condition *contract.Condition // nil in the body
	Name      string
}

func (x Expression) String() string {
	if x.Condition != nil {
		return "contract " + x.Name
	}
	return "Go " + x.Name
}

// Both implementations return either an integer or (when n is nil) a bool.
func Equal(want any, n *big.Int, b bool) bool {
	switch w := want.(type) {
	case bool:
		return n == nil && b == w
	case int:
		return n != nil && n.IsInt64() && n.Int64() == int64(w)
	case *big.Int:
		return n != nil && n.Cmp(w) == 0
	}
	return false
}

// Probe each operation even if a later comparison or short circuit masks
// its value. The tests already check the complete if, requires and ensures.
func Expressions(f targets.Function) []Expression {
	var out []Expression
	collect := func(root ast.Node, c *contract.Condition) {
		start := len(out)
		for node := range ast.Preorder(root) {
			switch node.(type) {
			case *ast.BinaryExpr, *ast.UnaryExpr:
				if node != root {
					x := node.(ast.Expr)
					out = append(out, Expression{x, c, types.ExprString(x)})
				}
			}
		}
		// Report a bad operand before the expression that consumes it.
		slices.Reverse(out[start:])
	}
	for node := range ast.Preorder(f.Decl.Body) {
		switch n := node.(type) {
		case *ast.IfStmt:
			collect(n.Cond, nil)
		case *ast.ReturnStmt:
			collect(n, nil)
		}
	}
	for _, c := range slices.Concat(f.Requires, f.Goals) {
		collect(c.Checked.Expr, c.Checked)
	}
	return out
}

func (row Row) Want(x Expression) any {
	if x.Condition != nil {
		return row.Contract[x.Name]
	}
	return row.Body[x.Name]
}

func wrap(n int) int { return (n+8)&15 - 8 }

func Examples(t *testing.T) []Example {
	t.Helper()
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	a := Example{Name: "Allocate", Source: strings.TrimPrefix(string(data), "package allocate")}
	b := Example{Name: "Compare", Source: `//proof:requires x + y < 0 || !b
//proof:ensures r == (x != y && b)
//proof:ensures (x + y <= -y) != r
//proof:ensures (x >= y || x - y > 0) && r != false
func Compare(x, y int, b bool) (r bool) {
	if x+y < -y && !b || x == y { return (x-y <= x) != b }
	return (x >= y) == (b && x != y)
}`}
	c := Example{Name: "Chain", Source: `//proof:ensures r == -(x - y) + (y + 1)
//proof:ensures 18446744073709551616 + x - y - 18446744073709551616 == r
//proof:ensures x - y - y < r
func Chain(x, y int) (r int) {
	if -(x-y)+(y+1) >= x { return x-y-y }
	return -(x-y)+(y+1)
}`}
	for x := -8; x <= 7; x++ {
		for y := -8; y <= 7; y++ {
			for amount := -8; amount <= 7; amount++ {
				a.Rows = append(a.Rows, allocate(x, y, amount))
			}
			for _, flag := range []bool{false, true} {
				b.Rows = append(b.Rows, compare(x, y, flag))
			}
			c.Rows = append(c.Rows, chain(x, y))
		}
	}
	if len(a.Rows) != 4096 || len(b.Rows) != 512 || len(c.Rows) != 256 {
		t.Fatalf("incomplete 4-bit domains: Allocate=%d Compare=%d Chain=%d", len(a.Rows), len(b.Rows), len(c.Rows))
	}
	return []Example{a, b, c}
}

func allocate(u, l, a int) Row {
	reject := a > wrap(l-u)
	r := wrap(u + a)
	if reject {
		r = u
	}
	return Row{
		Inputs: []any{u, l, a}, Taken: reject, Result: r,
		Requires: []bool{u >= 0, l >= u, a >= 0},
		Goals:    []bool{r <= l, r >= u, a > l-u || r == u+a, a <= l-u || r == u},
		Body:     map[string]any{"limit - used": wrap(l - u), "used + amount": wrap(u + a)},
		Contract: map[string]any{
			"limit - used": l - u, "used + amount": u + a,
			"amount > limit - used": a > l-u, "result == used + amount": r == u+a,
			"amount <= limit - used": a <= l-u, "result == used": r == u,
		},
	}
}

func compare(x, y int, b bool) Row {
	taken := wrap(x+y) < wrap(-y) && !b || x == y
	r := (x >= y) == (b && x != y)
	if taken {
		r = (wrap(x-y) <= x) != b
	}
	return Row{
		Inputs: []any{x, y, b}, Taken: taken, Result: r,
		Requires: []bool{x+y < 0 || !b},
		Goals:    []bool{r == (x != y && b), (x+y <= -y) != r, (x >= y || x-y > 0) && r != false},
		Body: map[string]any{
			"x + y": wrap(x + y), "-y": wrap(-y), "x - y": wrap(x - y),
			"x + y < -y": wrap(x+y) < wrap(-y), "!b": !b, "x == y": x == y,
			"x + y < -y && !b": wrap(x+y) < wrap(-y) && !b,
			"x - y <= x":       wrap(x-y) <= x, "(x - y <= x) != b": (wrap(x-y) <= x) != b,
			"x >= y": x >= y, "x != y": x != y, "b && x != y": b && x != y,
			"(x >= y) == (b && x != y)": (x >= y) == (b && x != y),
		},
		Contract: map[string]any{
			"x + y": x + y, "-y": -y, "x - y": x - y,
			"x + y < 0": x+y < 0, "!b": !b, "x != y": x != y, "x != y && b": x != y && b,
			"x + y <= -y": x+y <= -y, "x >= y": x >= y, "x - y > 0": x-y > 0,
			"x >= y || x - y > 0": x >= y || x-y > 0, "r != false": r,
		},
	}
}

func chain(x, y int) Row {
	diff, inc := wrap(x-y), wrap(y+1)
	sum := wrap(wrap(-diff) + inc)
	taken := sum >= x
	r := sum
	if taken {
		r = wrap(diff - y)
	}
	huge := new(big.Int).Lsh(big.NewInt(1), 64)
	plus := new(big.Int).Add(huge, big.NewInt(int64(x)))
	minus := new(big.Int).Sub(plus, big.NewInt(int64(y)))
	return Row{
		Inputs: []any{x, y}, Taken: taken, Result: r,
		Goals: []bool{r == -(x-y)+(y+1), x-y == r, x-y-y < r},
		Body: map[string]any{
			"x - y": diff, "y + 1": inc, "-(x - y)": wrap(-diff),
			"-(x - y) + (y + 1)": sum, "x - y - y": wrap(diff - y),
		},
		Contract: map[string]any{
			"x - y": x - y, "y + 1": y + 1, "-(x - y)": -(x - y),
			"-(x - y) + (y + 1)": -(x - y) + (y + 1), "x - y - y": x - y - y,
			"18446744073709551616 + x": plus, "18446744073709551616 + x - y": minus,
			"18446744073709551616 + x - y - 18446744073709551616": x - y,
		},
	}
}
