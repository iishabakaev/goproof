// Package concrete interprets checked targets without executing user code.
package concrete

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/big"

	"github.com/iishabakaev/goproof/internal/targets"
)

// Value represents a signed Go int or a bool. The zero value is invalid.
type Value struct {
	Kind types.BasicKind
	Int  int64
	Bool bool
}

func Integer(n int64) Value { return Value{Kind: types.Int, Int: n} }
func Boolean(b bool) Value  { return Value{Kind: types.Bool, Bool: b} }

type Branch struct {
	If    *ast.IfStmt
	Taken bool
}

type Execution struct {
	Requires []bool
	Path     []Branch
	Return   *ast.ReturnStmt
	Result   Value
	Ensures  []bool
}

// Evaluate takes inputs in signature order. Conditions follow Requires and Goals
// respectively. A false precondition is recorded and does not stop evaluation.
func Evaluate(ctx context.Context, f targets.Function, inputs []Value) (Execution, error) {
	if f.IntBits != 32 && f.IntBits != 64 {
		return Execution{}, fmt.Errorf("unsupported int width %d", f.IntBits)
	}
	return evaluate(ctx, f, inputs, f.IntBits)
}

// Tests can exercise the same interpreter at a smaller model width.
func evaluate(ctx context.Context, f targets.Function, inputs []Value, bits int) (Execution, error) {
	if err := ctx.Err(); err != nil {
		return Execution{}, err
	}
	if f.Status != targets.Ready {
		return Execution{}, fmt.Errorf("target is not ready: %s", f.Status)
	}
	params := f.Signature.Params()
	if len(inputs) != params.Len() {
		return Execution{}, fmt.Errorf("got %d inputs, want %d", len(inputs), params.Len())
	}
	e := evaluator{ctx: ctx, vars: make(map[types.Object]operand)}
	for i, v := range inputs {
		if err := ctx.Err(); err != nil {
			return Execution{}, err
		}
		p := params.At(i)
		switch {
		case p.Type() == types.Typ[types.Int] && v == Integer(v.Int) && signed(v.Int, bits) == v.Int:
			e.vars[p] = operand{n: big.NewInt(v.Int)}
		case p.Type() == types.Typ[types.Bool] && v == Boolean(v.Bool):
			e.vars[p] = operand{b: v.Bool}
		default:
			return Execution{}, fmt.Errorf("invalid input for %s (%d-bit int): %+v", p, bits, v)
		}
	}
	var out Execution
	var err error
	out.Requires, err = e.conditions(f.Requires)
	if err != nil {
		return Execution{}, err
	}
	body := e
	body.bits = bits
	body.info = f.Package.TypesInfo
	body.uses = body.info.Uses
	if err := body.exec(f.Decl.Body, &out); err != nil {
		return Execution{}, err
	}
	if out.Return == nil {
		return Execution{}, fmt.Errorf("no return reached")
	}
	result, err := body.expr(out.Return.Results[0])
	if err != nil {
		return Execution{}, err
	}
	e.vars[f.Signature.Results().At(0)] = result
	if result.n != nil {
		out.Result = Integer(result.n.Int64())
	} else {
		out.Result = Boolean(result.b)
	}
	out.Ensures, err = e.conditions(f.Goals)
	if err != nil {
		return Execution{}, err
	}
	if err := ctx.Err(); err != nil {
		return Execution{}, err
	}
	return out, nil
}

type evaluator struct {
	ctx  context.Context
	vars map[types.Object]operand
	uses map[*ast.Ident]types.Object
	info *types.Info // body only
	bits int         // zero for exact contract arithmetic
}

func (e evaluator) conditions(cs []targets.Condition) ([]bool, error) {
	values := make([]bool, len(cs))
	for i, c := range cs {
		e.uses = c.Checked.Uses
		v, err := e.expr(c.Checked.Expr)
		if err != nil {
			return nil, err
		}
		values[i] = v.b
	}
	return values, nil
}

func (e evaluator) exec(stmt ast.Stmt, out *Execution) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	switch s := stmt.(type) {
	case *ast.BlockStmt:
		for _, child := range s.List {
			if err := e.exec(child, out); err != nil {
				return err
			}
			if out.Return != nil {
				break
			}
		}
	case *ast.IfStmt:
		cond, err := e.expr(s.Cond)
		if err != nil {
			return err
		}
		out.Path = append(out.Path, Branch{s, cond.b})
		if cond.b {
			return e.exec(s.Body, out)
		}
		if s.Else != nil {
			return e.exec(s.Else, out)
		}
	case *ast.ReturnStmt:
		out.Return = s
	default:
		return fmt.Errorf("unexpected statement %T", stmt)
	}
	return nil
}

// An operand is immutable. A nil n denotes a boolean.
type operand struct {
	n *big.Int
	b bool
}

func signed(n int64, bits int) int64 {
	shift := 64 - bits
	return n << shift >> shift
}

func (e evaluator) integer(n *big.Int) operand {
	if e.bits != 0 {
		// Uint64 reads the low bits of the magnitude after masking.
		n.And(n, new(big.Int).SetUint64(^uint64(0)))
		n.SetInt64(signed(int64(n.Uint64()), e.bits))
	}
	return operand{n: n}
}

func (e evaluator) expr(expr ast.Expr) (operand, error) {
	if err := e.ctx.Err(); err != nil {
		return operand{}, err
	}
	if e.info != nil {
		// Fold before descending: untyped intermediates may exceed the target range.
		if c := e.info.Types[expr].Value; c != nil {
			if c.Kind() == constant.Bool {
				return operand{b: constant.BoolVal(c)}, nil
			}
			n, ok := constant.Int64Val(c)
			if !ok || signed(n, e.bits) != n {
				return operand{}, fmt.Errorf("constant %s outside int%d", c, e.bits)
			}
			return operand{n: big.NewInt(n)}, nil
		}
	}
	switch x := expr.(type) {
	case *ast.Ident:
		obj := e.uses[x]
		if v, ok := e.vars[obj]; ok {
			return v, nil
		}
		if c, ok := obj.(*types.Const); ok && c.Val().Kind() == constant.Bool {
			return operand{b: constant.BoolVal(c.Val())}, nil
		}
		return operand{}, fmt.Errorf("unbound name %s", x.Name)
	case *ast.BasicLit:
		if e.info == nil {
			if n, ok := new(big.Int).SetString(x.Value, 10); ok {
				return operand{n: n}, nil
			}
		}
	case *ast.ParenExpr:
		return e.expr(x.X)
	case *ast.UnaryExpr:
		a, err := e.expr(x.X)
		if err != nil {
			return operand{}, err
		}
		switch x.Op {
		case token.NOT:
			return operand{b: !a.b}, nil
		case token.SUB:
			return e.integer(new(big.Int).Neg(a.n)), nil
		}
	case *ast.BinaryExpr:
		a, err := e.expr(x.X)
		if err != nil {
			return operand{}, err
		}
		if x.Op == token.LAND && !a.b || x.Op == token.LOR && a.b {
			return a, nil
		}
		b, err := e.expr(x.Y)
		if err != nil {
			return operand{}, err
		}
		switch x.Op {
		case token.LAND, token.LOR:
			return b, nil
		case token.ADD:
			return e.integer(new(big.Int).Add(a.n, b.n)), nil
		case token.SUB:
			return e.integer(new(big.Int).Sub(a.n, b.n)), nil
		case token.EQL, token.NEQ:
			equal := a.b == b.b
			if a.n != nil {
				equal = a.n.Cmp(b.n) == 0
			}
			return operand{b: equal == (x.Op == token.EQL)}, nil
		case token.LSS:
			return operand{b: a.n.Cmp(b.n) < 0}, nil
		case token.LEQ:
			return operand{b: a.n.Cmp(b.n) <= 0}, nil
		case token.GTR:
			return operand{b: a.n.Cmp(b.n) > 0}, nil
		case token.GEQ:
			return operand{b: a.n.Cmp(b.n) >= 0}, nil
		}
	}
	return operand{}, fmt.Errorf("unexpected expression %T", expr)
}
