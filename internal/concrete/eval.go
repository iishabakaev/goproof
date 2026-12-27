// Package concrete interprets checked targets without executing user code.
package concrete

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"math/big"
	"strconv"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

// Value represents a signed Go int, a bool or a byte string. The zero value is invalid.
type Value struct {
	Kind  types.BasicKind
	Int   int64
	Bool  bool
	Bytes string
}

func String(s string) Value { return Value{Kind: types.String, Bytes: s} }
func Integer(n int64) Value { return Value{Kind: types.Int, Int: n} }
func Boolean(b bool) Value  { return Value{Kind: types.Bool, Bool: b} }

// Text preserves arbitrary bytes, including malformed UTF-8, as Go literals.
func (v Value) Text() string {
	switch v.Kind {
	case types.String:
		return strconv.Quote(v.Bytes)
	case types.Bool:
		return strconv.FormatBool(v.Bool)
	default:
		return strconv.FormatInt(v.Int, 10)
	}
}

type Branch struct {
	If    *ast.IfStmt
	Taken bool
}

// Execution records the statements reached by interpreting the AST,
// independently of the paths enumerated for symbolic execution.
type Execution struct {
	Steps    []ast.Stmt // declarations, assignments, discarded calls and branch tests
	Requires []bool
	Path     []Branch
	Return   *ast.ReturnStmt
	Results  []Value // scalar leaves in targets.Function.Outputs order
	Ensures  []bool
}

// Evaluate takes scalar leaves in f.Inputs order. Conditions follow Requires and Goals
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
	if len(inputs) != len(f.Inputs) {
		return Execution{}, fmt.Errorf("got %d input leaves, want %d", len(inputs), len(f.Inputs))
	}
	e := evaluator{ctx: ctx, vars: make(map[subset.Place]operand), calls: &targets.CallBudget{}}
	for i, v := range inputs {
		if err := ctx.Err(); err != nil {
			return Execution{}, err
		}
		leaf := f.Inputs[i]
		switch {
		case leaf.Kind == types.Int && v == Integer(v.Int) && signed(v.Int, bits) == v.Int:
			e.vars[leaf.Place] = operand{kind: types.Int, n: big.NewInt(v.Int)}
		case leaf.Kind == types.Bool && v == Boolean(v.Bool):
			e.vars[leaf.Place] = boolean(v.Bool)
		case leaf.Kind == types.String && v == String(v.Bytes):
			e.vars[leaf.Place] = operand{kind: types.String, s: v.Bytes}
		default:
			return Execution{}, fmt.Errorf("invalid input for %s%s (%d-bit int): %+v", leaf.Place.Root.Name(), leaf.Place.Path, bits, v)
		}
	}
	return e.run(f, bits, false)
}

func (e evaluator) run(f targets.Function, bits int, nested bool) (Execution, error) {
	var out Execution
	var err error
	out.Requires, err = e.conditions(f.Requires)
	if err != nil {
		return Execution{}, err
	}
	if nested {
		for i, ok := range out.Requires {
			if !ok {
				return Execution{}, fmt.Errorf("false requires at %v", f.Requires[i].Position)
			}
		}
	}
	body := e
	// Operands are immutable. Replacing a leaf must not change the
	// parameter values seen by the postconditions.
	body.vars = maps.Clone(e.vars)
	for v := range f.Signature.Results().Variables() {
		body.store(subset.Place{Root: v}, v.Type(), zero(v.Type()))
	}
	body.bits = bits
	body.fn = &f
	body.info = f.Package.TypesInfo
	body.uses = body.info.Uses
	if err := body.exec(f.Decl.Body, &out); err != nil {
		return Execution{}, err
	}
	if out.Return == nil {
		return Execution{}, fmt.Errorf("no return reached")
	}
	if len(out.Return.Results) > 0 {
		values, err := body.list(out.Return.Results)
		if err != nil {
			return Execution{}, err
		}
		if len(values) != f.Signature.Results().Len() {
			return Execution{}, fmt.Errorf("wrong return arity")
		}
		for i, v := range values {
			r := f.Signature.Results().At(i)
			body.store(subset.Place{Root: r}, r.Type(), v)
		}
	}
	for _, leaf := range f.Outputs {
		v := body.vars[leaf.Place]
		if v.kind != leaf.Kind {
			return Execution{}, fmt.Errorf("wrong result kind")
		}
		e.vars[leaf.Place] = v
		switch v.kind {
		case types.Int:
			out.Results = append(out.Results, Integer(v.n.Int64()))
		case types.Bool:
			out.Results = append(out.Results, Boolean(v.b))
		case types.String:
			out.Results = append(out.Results, String(v.s))
		}
	}
	out.Ensures, err = e.conditions(f.Goals)
	if err != nil {
		return Execution{}, err
	}
	if nested {
		for i, ok := range out.Ensures {
			if !ok {
				return Execution{}, fmt.Errorf("false ensures at %v", f.Goals[i].Position)
			}
		}
	}
	if err := e.ctx.Err(); err != nil {
		return Execution{}, err
	}
	return out, nil
}

type evaluator struct {
	ctx   context.Context
	fn    *targets.Function
	calls *targets.CallBudget
	vars  map[subset.Place]operand
	uses  map[*ast.Ident]types.Object
	info  *types.Info // body only
	bits  int         // zero for exact contract arithmetic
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
	case *ast.EmptyStmt:
	case *ast.DeclStmt:
		out.Steps = append(out.Steps, s)
		for _, spec := range s.Decl.(*ast.GenDecl).Specs {
			vs := spec.(*ast.ValueSpec)
			if err := e.assign(subset.Names(vs), vs.Values); err != nil {
				return err
			}
		}
	case *ast.AssignStmt:
		out.Steps = append(out.Steps, s)
		return e.assign(s.Lhs, s.Rhs)
	case *ast.ExprStmt:
		out.Steps = append(out.Steps, s)
		_, err := e.call(ast.Unparen(s.X).(*ast.CallExpr))
		return err
	case *ast.IfStmt:
		if s.Init != nil {
			if err := e.exec(s.Init, out); err != nil {
				return err
			}
		}
		out.Steps = append(out.Steps, s)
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

// An operand is immutable. Contract integers need not fit a machine word.
type operand struct {
	kind   types.BasicKind
	n      *big.Int
	b      bool
	s      string
	fields []operand // only composite temporaries, in declaration order
}

func boolean(b bool) operand { return operand{kind: types.Bool, b: b} }

func (e evaluator) constant(c constant.Value) (operand, error) {
	switch c.Kind() {
	case constant.Bool:
		return boolean(constant.BoolVal(c)), nil
	case constant.String:
		return operand{kind: types.String, s: constant.StringVal(c)}, nil
	case constant.Int:
		n, ok := new(big.Int).SetString(c.ExactString(), 10)
		if !ok || e.bits != 0 && (!n.IsInt64() || signed(n.Int64(), e.bits) != n.Int64()) {
			return operand{}, fmt.Errorf("constant %s outside int%d", c, e.bits)
		}
		return operand{kind: types.Int, n: n}, nil
	}
	return operand{}, fmt.Errorf("unsupported constant")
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
	return operand{kind: types.Int, n: n}
}

func (e evaluator) expr(expr ast.Expr) (operand, error) {
	if err := e.ctx.Err(); err != nil {
		return operand{}, err
	}
	if e.info != nil {
		// Fold before descending: untyped intermediates may exceed the target range.
		if c := e.info.Types[expr].Value; c != nil {
			return e.constant(c)
		}
	}
	switch x := expr.(type) {
	case *ast.CallExpr:
		values, err := e.call(x)
		if err != nil {
			return operand{}, err
		}
		if len(values) != 1 {
			return operand{}, fmt.Errorf("expected a single result")
		}
		return values[0], nil
	case *ast.Ident, *ast.SelectorExpr:
		place, obj := subset.Resolve(x, e.uses)
		if v, ok := e.vars[place]; ok {
			return v, nil
		}
		if e.info != nil {
			if place.Root != nil {
				return e.read(place, e.info.TypeOf(x))
			}
			if sel, ok := x.(*ast.SelectorExpr); ok {
				base, err := e.expr(sel.X)
				if err != nil {
					return operand{}, err
				}
				i := e.info.Selections[sel].Index()[0]
				return base.fields[i], nil
			}
		}
		if obj != nil && e.info == nil {
			return e.constant(obj.Val())
		}
		return operand{}, fmt.Errorf("unbound expression %s", types.ExprString(x))
	case *ast.CompositeLit:
		return e.literal(x)
	case *ast.BasicLit:
		if e.info == nil {
			if x.Kind == token.STRING {
				s, err := strconv.Unquote(x.Value)
				return operand{kind: types.String, s: s}, err
			}
			if n, ok := new(big.Int).SetString(x.Value, 10); ok {
				return operand{kind: types.Int, n: n}, nil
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
			return boolean(!a.b), nil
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
			switch a.kind {
			case types.Int:
				equal = a.n.Cmp(b.n) == 0
			case types.String:
				equal = a.s == b.s
			}
			return boolean(equal == (x.Op == token.EQL)), nil
		case token.LSS:
			return boolean(a.n.Cmp(b.n) < 0), nil
		case token.LEQ:
			return boolean(a.n.Cmp(b.n) <= 0), nil
		case token.GTR:
			return boolean(a.n.Cmp(b.n) > 0), nil
		case token.GEQ:
			return boolean(a.n.Cmp(b.n) >= 0), nil
		}
	}
	return operand{}, fmt.Errorf("unexpected expression %T", expr)
}
