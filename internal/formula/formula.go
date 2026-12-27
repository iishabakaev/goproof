// Package formula translates Ready functions to SMT-LIB terms.
// The caller combines path guards and selects assertions for each query.
package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

// Symbol describes a name suitable for get-value. Bits is zero for Bool.
type Symbol struct {
	Name string
	Bits int
	Kind types.BasicKind
}

func (s Symbol) declaration(linear bool) string {
	sort := "Bool"
	if s.Bits != 0 {
		sort = "Int"
		if !linear {
			sort = fmt.Sprintf("(_ BitVec %d)", s.Bits)
		}
	}
	return fmt.Sprintf("(declare-const %s %s)\n", s.Name, sort)
}

// Encoder keeps the function's entry and return symbols separate from
// the mutable state used to encode an individual path.
type Encoder struct {
	Header  string   // input declarations and domain, the solver sets the logic
	Inputs  []Symbol // scalar leaves in fn.Inputs order
	Outputs []Symbol // scalar leaves in fn.Outputs order
	P       string   // conjunction of requires
	// CheckCall receives a closed counterexample predicate over the root
	// inputs before the call's body is expanded. Only nil discharges it.
	CheckCall func(*ast.CallExpr, targets.Condition, string) error

	fn            targets.Function
	width         int
	names         map[subset.Place]term // contract snapshot, cloned for each path
	strings       stringTable
	linear        bool
	half, modulus string
	expansion     *expansion
	defs          *bindings // fresh per root path, shared across its call frames
	conditions    []string  // branch prefix and short-circuit guards
	inlined       bool
}

// New retains the QF_BV encoding for standalone solver queries.
func New(ctx context.Context, fn targets.Function) (*Encoder, error) {
	return newEncoder(ctx, fn, fn.IntBits, false)
}

// NewLinear uses mathematical integers with a bounded input domain. Only
// arithmetic in the Go body wraps. Contracts use Int operations directly.
func NewLinear(ctx context.Context, fn targets.Function) (*Encoder, error) {
	return newEncoder(ctx, fn, fn.IntBits, true)
}

func newEncoder(ctx context.Context, fn targets.Function, width int, linear bool) (*Encoder, error) {
	if fn.IntBits != 32 && fn.IntBits != 64 {
		return nil, fmt.Errorf("invalid int width %d", fn.IntBits)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if fn.Status != targets.Ready {
		return nil, fmt.Errorf("function is not ready")
	}
	e := &Encoder{fn: fn, width: width, names: make(map[subset.Place]term), linear: linear, expansion: &expansion{}}
	if err := e.collectStrings(ctx); err != nil {
		return nil, err
	}
	if linear {
		e.half = new(big.Int).Lsh(big.NewInt(1), uint(width-1)).String()
		e.modulus = new(big.Int).Lsh(big.NewInt(1), uint(width)).String()
	}
	symbol := func(name string, kind types.BasicKind) Symbol {
		s := Symbol{Name: name, Kind: kind}
		switch kind {
		case types.Int:
			s.Bits = width
		case types.String:
			s.Bits = e.strings.width()
		}
		return s
	}
	var b strings.Builder
	for _, leaf := range fn.Inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s := symbol("arg"+strconv.Itoa(len(e.Inputs)), leaf.Kind)
		e.Inputs = append(e.Inputs, s)
		e.names[leaf.Place] = term{s.Name, s.Bits}
		b.WriteString(s.declaration(linear))
		if s.Kind == types.String {
			b.WriteString(e.stringDomain(s))
		} else if linear && s.Kind == types.Int {
			fmt.Fprintf(&b, "(assert (and (<= (- %s) %s) (< %s %s)))\n", e.half, s.Name, s.Name, e.half)
		}
	}
	e.Header = b.String()
	for i, leaf := range fn.Outputs {
		name := "out"
		if len(fn.Outputs) > 1 {
			name += strconv.Itoa(i)
		}
		s := symbol(name, leaf.Kind)
		e.Outputs = append(e.Outputs, s)
		e.names[leaf.Place] = term{s.Name, s.Bits}
	}
	parts := make([]string, 0, len(fn.Requires))
	for _, r := range fn.Requires {
		p, err := e.condition(ctx, r.Checked)
		if err != nil {
			return nil, err
		}
		parts = append(parts, p)
	}
	e.P = conjunction(parts)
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

// Goal returns Q_i in fn.Goals order, using the entry and output symbols.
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

// For H = 2^(w-1), (x + H) mod 2H - H is the unique signed w-bit
// representative, including for negative x and negation of MinInt.
func (e *Encoder) arithmetic(text string, c *contract.Condition) term {
	if c == nil {
		text = "(- (mod (+ " + text + " " + e.half + ") " + e.modulus + ") " + e.half + ")"
	}
	return term{text, e.width}
}

func integer(n int64) string {
	s := strconv.FormatInt(n, 10)
	if n < 0 {
		return "(- " + s[1:] + ")"
	}
	return s
}

func (t term) extend(bits int) string {
	if bits == t.bits {
		return t.text
	}
	return fmt.Sprintf("((_ sign_extend %d) %s)", bits-t.bits, t.text)
}

// Input is a checked decimal literal or go/constant's exact signed decimal.
func (e *Encoder) exactInteger(decimal string) (term, error) {
	digits, negative := strings.CutPrefix(decimal, "-")
	if e.linear {
		if negative {
			return term{"(- " + digits + ")", e.width}, nil
		}
		return term{digits, e.width}, nil
	}
	// 10^d < 2^(4d), plus a sign bit.
	if len(digits) > (math.MaxInt-1)/4 {
		return term{}, fmt.Errorf("literal width overflow")
	}
	bits := 4*len(digits) + 1
	text := "(_ bv" + digits + " " + strconv.Itoa(bits) + ")"
	if negative {
		text = "(bvneg " + text + ")"
	}
	return term{text, bits}, nil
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
			switch v.Kind() {
			case constant.Bool:
				return term{v.ExactString(), 0}, nil
			case constant.String:
				return e.stringTerm(constant.StringVal(v))
			case constant.Int:
			default:
				return term{}, fmt.Errorf("unsupported Go constant")
			}
			n, ok := constant.Int64Val(v)
			if !ok || n < math.MinInt64>>(64-e.width) || n > math.MaxInt64>>(64-e.width) {
				return term{}, fmt.Errorf("constant outside int%d", e.width)
			}
			if e.linear {
				return term{integer(n), e.width}, nil
			}
			u := uint64(n) & ((uint64(1) << e.width) - 1)
			return term{fmt.Sprintf("(_ bv%d %d)", u, e.width), e.width}, nil
		}
	}
	switch n := x.(type) {
	case *ast.CallExpr:
		values, err := e.call(ctx, n)
		if err != nil {
			return term{}, err
		}
		if len(values) != 1 || len(values[0]) != 1 {
			return term{}, fmt.Errorf("non-scalar call")
		}
		return values[0][0], nil
	case *ast.Ident, *ast.SelectorExpr:
		place, obj := subset.Resolve(n, uses)
		if s, ok := e.names[place]; ok {
			return s, nil
		}
		if sel, ok := n.(*ast.SelectorExpr); ok && c == nil && place.Root == nil && obj == nil {
			fields, err := e.selection(ctx, sel)
			if err != nil {
				return term{}, err
			}
			if len(fields) != 1 {
				return term{}, fmt.Errorf("non-scalar field")
			}
			return fields[0], nil
		}
		if obj != nil && c != nil {
			v := obj.Val()
			switch v.Kind() {
			case constant.Bool:
				return term{v.ExactString(), 0}, nil
			case constant.String:
				return e.stringTerm(constant.StringVal(v))
			case constant.Int:
				return e.exactInteger(v.ExactString())
			}
		}
	case *ast.BasicLit:
		if c != nil {
			if n.Kind == token.STRING {
				s, err := strconv.Unquote(n.Value)
				if err != nil {
					return term{}, err
				}
				return e.stringTerm(s)
			}
			return e.exactInteger(n.Value)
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
			if e.linear {
				return e.arithmetic("(- "+a.text+")", c), ctx.Err()
			}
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
		prefix := e.conditions
		if c == nil && !e.inlined && (n.Op == token.LAND || n.Op == token.LOR) {
			guard := a.text
			if n.Op == token.LOR {
				guard = "(not " + guard + ")"
			}
			e.conditions = append(e.conditions, guard)
		}
		b, err := e.expr(ctx, n.Y, c)
		e.conditions = prefix
		if err != nil {
			return term{}, err
		}
		op, ok := operators[n.Op]
		if !ok {
			return term{}, fmt.Errorf("unsupported operator %s", n.Op)
		}
		if e.linear {
			switch n.Op {
			case token.ADD, token.SUB:
				return e.arithmetic("("+n.Op.String()+" "+a.text+" "+b.text+")", c), ctx.Err()
			case token.LSS, token.LEQ, token.GTR, token.GEQ:
				op = n.Op.String()
			}
			return term{"(" + op + " " + a.text + " " + b.text + ")", 0}, ctx.Err()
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
