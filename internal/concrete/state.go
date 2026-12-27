package concrete

import (
	"fmt"
	"go/ast"
	"go/types"
	"math/big"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

func zero(t types.Type) operand {
	if subset.IsReference(t) {
		return operand{kind: subset.Reference}
	}
	v := operand{kind: subset.Kind(t)}
	switch v.kind {
	case types.Int:
		v.n = new(big.Int)
	case types.Invalid:
		fields := t.Underlying().(*types.Struct)
		v.fields = make([]operand, 0, fields.NumFields())
		for field := range fields.Fields() {
			v.fields = append(v.fields, zero(field.Type()))
		}
	}
	return v
}

// Only scalar leaves live in vars. Reading a record captures a fresh
// temporary, independent of all later writes to its source or copies.
func (e evaluator) read(p subset.Place, t types.Type) (operand, error) {
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		v, found := e.vars[p]
		if !found {
			return operand{}, fmt.Errorf("unbound leaf %s%s", p.Root.Name(), p.Path)
		}
		return v, nil
	}
	var v operand
	for field := range fields.Fields() {
		f, err := e.read(p.Field(field), field.Type())
		if err != nil {
			return operand{}, err
		}
		v.fields = append(v.fields, f)
	}
	return v, nil
}

func (e evaluator) store(p subset.Place, t types.Type, v operand) {
	if fields, ok := t.Underlying().(*types.Struct); ok {
		for i, f := range v.fields {
			field := fields.Field(i)
			e.store(p.Field(field), field.Type(), f)
		}
	} else {
		e.vars[p] = v
	}
}

func (e evaluator) literal(lit *ast.CompositeLit) (operand, error) {
	t := e.info.TypeOf(lit)
	v := zero(t)
	for i, x := range lit.Elts {
		if kv, ok := x.(*ast.KeyValueExpr); ok {
			field := e.uses[kv.Key.(*ast.Ident)]
			_, index, _ := types.LookupFieldOrMethod(t, false, field.Pkg(), field.Name())
			i = index[0]
			x = kv.Value
		}
		f, err := e.expr(x)
		if err != nil {
			return operand{}, err
		}
		v.fields[i] = f
	}
	return v, nil
}

func (e evaluator) list(exprs []ast.Expr) ([]operand, error) {
	if len(exprs) == 1 {
		if call, ok := ast.Unparen(exprs[0]).(*ast.CallExpr); ok && !subset.IsLen(call, e.uses) {
			return e.call(call)
		}
	}
	values := make([]operand, len(exprs))
	for i, x := range exprs {
		v, err := e.expr(x)
		if err != nil {
			return nil, err
		}
		values[i] = v
	}
	return values, nil
}

func (e evaluator) assign(lhs, rhs []ast.Expr) error {
	if call := subset.MakeSlice(rhs, e.uses); call != nil {
		p, _ := subset.Destination(lhs[0], e.info)
		return e.allocate(p, call)
	}
	var cells map[int]address
	for i, x := range lhs {
		if cell, ok := ast.Unparen(x).(*ast.IndexExpr); ok {
			a, err := e.address(cell)
			if err != nil {
				return err
			}
			if cells == nil {
				cells = make(map[int]address)
			}
			cells[i] = a
		}
	}
	values, err := e.list(rhs)
	if err != nil {
		return err
	}
	if len(rhs) > 0 && len(values) != len(lhs) {
		return fmt.Errorf("wrong assignment arity")
	}
	// All operands were evaluated in the old state. Commit left to right.
	for i, x := range lhs {
		if err := e.ctx.Err(); err != nil {
			return err
		}
		if a, ok := cells[i]; ok {
			v := values[i].n.Int64()
			if err := e.record(a.access(v, "")); err != nil {
				return err
			}
			a.slice.set(a.index, v)
			continue
		}
		p, t := subset.Destination(x, e.info)
		if p.Root == nil {
			continue
		}
		if len(values) == 0 {
			e.store(p, t, zero(t))
		} else {
			e.store(p, t, values[i])
		}
	}
	return nil
}

// Evaluate the actuals before creating the callee's parameter storage.
// Body accesses join the caller's trace. Branches and locals stay private.
func (e evaluator) call(x *ast.CallExpr) ([]operand, error) {
	if err := e.ctx.Err(); err != nil {
		return nil, err
	}
	g := e.fn.Callee(x)
	if g == nil || g.Status != targets.Ready {
		return nil, e.fn.CallError(x, "missing dependency")
	}
	if err := e.calls.Enter(*e.fn, x); err != nil {
		return nil, err
	}
	defer e.calls.Leave()
	args, err := e.list(x.Args)
	if err != nil {
		return nil, err
	}
	if len(args) != g.Signature.Params().Len() {
		return nil, fmt.Errorf("wrong argument count")
	}
	child := evaluator{ctx: e.ctx, calls: e.calls, memory: e.memory, goal: len(g.Goals), trace: e.trace, vars: make(map[subset.Place]operand)}
	for i, arg := range args {
		v := g.Signature.Params().At(i)
		child.store(subset.Place{Root: v}, v.Type(), arg)
	}
	if _, err := child.run(*g, e.bits, true); err != nil {
		return nil, err
	}
	var values []operand
	for r := range g.Signature.Results().Variables() {
		v, err := child.read(subset.Place{Root: r}, r.Type())
		if err != nil {
			return nil, err
		}
		values = append(values, v)
	}
	return values, nil
}
