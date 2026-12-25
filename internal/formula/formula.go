// Package formula translates Ready functions to SMT-LIB terms in QF_BV.
// The caller combines branches and selects assertions for each solver query.
package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"strconv"
	"strings"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/targets"
)

// Symbol describes a name suitable for get-value. Bits is zero for Bool.
type Symbol struct {
	Name string
	Bits int
}

func (s Symbol) declaration() string {
	sort := "Bool"
	if s.Bits != 0 {
		sort = fmt.Sprintf("(_ BitVec %d)", s.Bits)
	}
	return fmt.Sprintf("(declare-const %s %s)\n", s.Name, sort)
}

type Encoder struct {
	Header string   // input declarations only, the solver sets the logic
	Inputs []Symbol // signature order
	Output Symbol
	P      string // conjunction of requires

	fn    targets.Function
	width int
	names map[types.Object]Symbol
}

func New(ctx context.Context, fn targets.Function) (*Encoder, error) {
	if fn.IntBits != 32 && fn.IntBits != 64 {
		return nil, fmt.Errorf("invalid int width %d", fn.IntBits)
	}
	return newEncoder(ctx, fn, fn.IntBits)
}

func newEncoder(ctx context.Context, fn targets.Function, width int) (*Encoder, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fn.Status != targets.Ready {
		return nil, fmt.Errorf("function is not ready")
	}
	e := &Encoder{fn: fn, width: width, names: make(map[types.Object]Symbol)}
	symbol := func(name string, v *types.Var) Symbol {
		s := Symbol{Name: name}
		if v.Type() == types.Typ[types.Int] {
			s.Bits = width
		}
		return s
	}
	var b strings.Builder
	for v := range fn.Signature.Params().Variables() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := symbol("arg"+strconv.Itoa(len(e.Inputs)), v)
		e.Inputs = append(e.Inputs, s)
		e.names[v] = s
		b.WriteString(s.declaration())
	}
	e.Header = b.String()
	result := fn.Signature.Results().At(0)
	e.Output = symbol("out", result)
	e.names[result] = e.Output
	parts := make([]string, 0, len(fn.Requires))
	for _, r := range fn.Requires {
		p, err := e.condition(ctx, r.Checked)
		if err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}
	switch len(parts) {
	case 0:
		e.P = "true"
	case 1:
		e.P = parts[0]
	default:
		e.P = "(and " + strings.Join(parts, " ") + ")"
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return e, nil
}

// Branch returns the predicate for the selected edge of an if.
func (e *Encoder) Branch(ctx context.Context, x ast.Expr, taken bool) (string, error) {
	t, err := e.expr(ctx, x, nil)
	if err != nil {
		return "", err
	}
	if t.bits != 0 {
		return "", fmt.Errorf("non-boolean branch")
	}
	if !taken {
		return "(not " + t.text + ")", nil
	}
	return t.text, nil
}

// Return binds Output to the machine expression of one return. Append this
// fragment once to Header for a goal query. The equality substitutes the same
// value at every use of the result and makes it available to get-value.
func (e *Encoder) Return(ctx context.Context, x ast.Expr) (string, error) {
	t, err := e.expr(ctx, x, nil)
	if err != nil {
		return "", err
	}
	if t.bits != e.Output.Bits {
		return "", fmt.Errorf("wrong return sort")
	}
	return e.Output.declaration() + "(assert (= " + e.Output.Name + " " + t.text + "))\n", nil
}

// Goal returns Q_i in fn.Goals order. Use it with Return for the chosen path.
func (e *Encoder) Goal(ctx context.Context, i int) (string, error) {
	if i < 0 || i >= len(e.fn.Goals) {
		return "", fmt.Errorf("invalid goal %d", i)
	}
	return e.condition(ctx, e.fn.Goals[i].Checked)
}

func (e *Encoder) condition(ctx context.Context, c *contract.Condition) (string, error) {
	if c == nil {
		return "", fmt.Errorf("missing condition")
	}
	t, err := e.expr(ctx, c.Expr, c)
	if err != nil {
		return "", err
	}
	if t.bits != 0 {
		return "", fmt.Errorf("non-boolean condition")
	}
	return t.text, ctx.Err()
}

type term struct {
	text string
	bits int // zero for Bool
}

func (t term) extend(bits int) string {
	if bits == t.bits {
		return t.text
	}
	return fmt.Sprintf("((_ sign_extend %d) %s)", bits-t.bits, t.text)
}

// A nil condition selects Go semantics. Fold the entire constant subtree
// before looking at its children, which need not fit the target int.
func (e *Encoder) expr(ctx context.Context, x ast.Expr, c *contract.Condition) (term, error) {
	if err := ctx.Err(); err != nil {
		return term{}, err
	}
	info := e.fn.Package.TypesInfo
	uses := info.Uses
	if c != nil {
		uses = c.Uses
		if _, ok := c.Types[x]; !ok {
			return term{}, fmt.Errorf("unchecked contract expression")
		}
	} else {
		tv, ok := info.Types[x]
		if !ok {
			return term{}, fmt.Errorf("untyped Go expression")
		}
		if v := tv.Value; v != nil {
			if v.Kind() == constant.Bool {
				return term{v.ExactString(), 0}, nil
			}
			n, ok := constant.Int64Val(v)
			if !ok || n < math.MinInt64>>(64-e.width) || n > math.MaxInt64>>(64-e.width) {
				return term{}, fmt.Errorf("constant outside int%d", e.width)
			}
			u := uint64(n) & ((uint64(1) << e.width) - 1)
			return term{fmt.Sprintf("(_ bv%d %d)", u, e.width), e.width}, nil
		}
	}
	switch n := x.(type) {
	case *ast.Ident:
		obj := uses[n]
		if s, ok := e.names[obj]; ok {
			return term{s.Name, s.Bits}, nil
		}
		if obj == types.Universe.Lookup("true") || obj == types.Universe.Lookup("false") {
			return term{obj.Name(), 0}, nil
		}
	case *ast.BasicLit:
		if c != nil {
			// Parse accepts only decimal digits. 10^d < 2^(4d), plus a sign bit.
			if len(n.Value) > (math.MaxInt-1)/4 {
				return term{}, fmt.Errorf("literal width overflow")
			}
			bits := 4*len(n.Value) + 1
			return term{"(_ bv" + n.Value + " " + strconv.Itoa(bits) + ")", bits}, nil
		}
	case *ast.ParenExpr:
		return e.expr(ctx, n.X, c)
	case *ast.UnaryExpr:
		a, err := e.expr(ctx, n.X, c)
		if err != nil {
			return term{}, err
		}
		switch n.Op {
		case token.NOT:
			return term{"(not " + a.text + ")", 0}, ctx.Err()
		case token.SUB:
			bits := a.bits
			if c != nil {
				if bits == math.MaxInt {
					return term{}, fmt.Errorf("expression width overflow")
				}
				bits++
			}
			return term{"(bvneg " + a.extend(bits) + ")", bits}, ctx.Err()
		}
	case *ast.BinaryExpr:
		a, err := e.expr(ctx, n.X, c)
		if err != nil {
			return term{}, err
		}
		b, err := e.expr(ctx, n.Y, c)
		if err != nil {
			return term{}, err
		}
		op, ok := operators[n.Op]
		if !ok {
			return term{}, fmt.Errorf("unsupported operator %s", n.Op)
		}
		bits := max(a.bits, b.bits)
		result := 0
		if n.Op == token.ADD || n.Op == token.SUB {
			// A signed sum or difference needs at most one more bit.
			if c != nil {
				if bits == math.MaxInt {
					return term{}, fmt.Errorf("expression width overflow")
				}
				bits++
			}
			result = bits
		}
		return term{"(" + op + " " + a.extend(bits) + " " + b.extend(bits) + ")", result}, ctx.Err()
	}
	return term{}, fmt.Errorf("unsupported expression %T", x)
}

var operators = map[token.Token]string{
	token.ADD: "bvadd", token.SUB: "bvsub",
	token.LSS: "bvslt", token.LEQ: "bvsle", token.GTR: "bvsgt", token.GEQ: "bvsge",
	token.EQL: "=", token.NEQ: "distinct", token.LAND: "and", token.LOR: "or",
}
