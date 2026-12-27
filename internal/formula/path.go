package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"strconv"
	"strings"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/subset"
)

// Definitions are nested lets, never free variables. Both coverage and
// the result equalities can therefore be used under arbitrary negations.
type bindings struct {
	prefix strings.Builder
	count  int
}

func (b *bindings) define(t term) term {
	// A copy of a symbol, numeral or boolean needs no new definition.
	if b == nil || !strings.HasPrefix(t.text, "(") {
		return t
	}
	name := "v" + strconv.Itoa(b.count)
	fmt.Fprintf(&b.prefix, "(let ((%s %s)) ", name, t.text)
	b.count++
	return term{name, t.bits}
}

func (b *bindings) wrap(expr string) string {
	if b == nil {
		return expr
	}
	return b.prefix.String() + expr + strings.Repeat(")", b.count)
}

func conjunction(parts []string) string {
	switch len(parts) {
	case 0:
		return "true"
	case 1:
		return parts[0]
	default:
		return "(and " + strings.Join(parts, " ") + ")"
	}
}

// Path computes the guard at the original decision points and binds the
// complete return tuple. The receiver copy owns the mutable body state.
func (e Encoder) Path(ctx context.Context, p paths.Path) (guard, bind string, err error) {
	x, err := e.Execute(ctx, p)
	return x.Guard, x.Bind, err
}

type Execution struct {
	Trace
	Guard, Bind, Failure string
}

func (e Encoder) Execute(ctx context.Context, p paths.Path) (Execution, error) {
	if err := ctx.Err(); err != nil {
		return Execution{}, err
	}
	e.defs = &bindings{}
	e.trace = &Trace{}
	if err := e.steps(ctx, p); err != nil {
		return Execution{}, err
	}
	bind, err := e.bindReturn(ctx, e.defs, p.Return.Results)
	if err != nil {
		return Execution{}, err
	}
	x := Execution{Guard: "true", Bind: bind, Trace: e.seal()}
	if len(e.conditions)+len(e.safety) > 0 {
		x.Guard = e.defs.wrap(e.reach())
	}
	var safe []string
	for _, r := range x.Reads {
		safe = append(safe, "(=> "+r.Active.Name+" "+r.Valid.Name+")")
	}
	if len(safe) != 0 {
		x.Failure = "(not " + conjunction(safe) + ")"
	}
	return x, ctx.Err()
}

func (e *Encoder) steps(ctx context.Context, p paths.Path) error {
	e.names = maps.Clone(e.names)
	e.locals = nil
	for _, leaf := range e.fn.Outputs {
		e.names[leaf.Place] = e.zero(leaf.Kind)
	}
	e.conditions, e.safety = nil, nil
	e.step, e.branch = 0, 0
	for _, step := range p.Steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		e.step++
		switch s := step.(type) {
		case *ast.DeclStmt:
			for _, spec := range s.Decl.(*ast.GenDecl).Specs {
				vs := spec.(*ast.ValueSpec)
				if err := e.assign(ctx, subset.Names(vs), vs.Values); err != nil {
					return err
				}
			}
		case *ast.AssignStmt:
			if err := e.assign(ctx, s.Lhs, s.Rhs); err != nil {
				return err
			}
		case *ast.ForStmt, *ast.RangeStmt:
			if err := e.fill(ctx, s); err != nil {
				return err
			}
		case *ast.IfStmt:
			i := e.branch
			if i >= len(p.Branches) || p.Branches[i].Cond != s.Cond {
				return fmt.Errorf("inconsistent path branch")
			}
			test, err := e.Branch(ctx, s.Cond, p.Branches[i].Taken)
			if err != nil {
				return err
			}
			e.conditions = append(e.conditions, test)
			e.branch++
		case *ast.ExprStmt:
			if _, err := e.call(ctx, ast.Unparen(s.X).(*ast.CallExpr)); err != nil {
				return err
			}
		case *ast.EmptyStmt:
		default:
			return fmt.Errorf("unexpected path step %T", step)
		}
	}
	if e.branch != len(p.Branches) || p.Return == nil {
		return fmt.Errorf("incomplete path")
	}
	return nil
}

// list preserves Go value boundaries even for a tuple containing an empty
// structure. A sole multi-valued call is evaluated once, before any writes.
func (e *Encoder) list(ctx context.Context, exprs []ast.Expr) ([][]term, error) {
	if len(exprs) == 1 {
		if _, ok := e.fn.Package.TypesInfo.TypeOf(exprs[0]).(*types.Tuple); ok {
			call, ok := ast.Unparen(exprs[0]).(*ast.CallExpr)
			if !ok {
				return nil, fmt.Errorf("expected tuple call")
			}
			return e.call(ctx, call)
		}
	}
	values := make([][]term, len(exprs))
	for i, x := range exprs {
		v, err := e.value(ctx, x)
		if err != nil {
			return nil, err
		}
		values[i] = v
	}
	return values, nil
}

func (e *Encoder) results(ctx context.Context, exprs []ast.Expr) ([]term, error) {
	var values []term
	if len(exprs) == 0 {
		for _, leaf := range e.fn.Outputs {
			values = append(values, e.names[leaf.Place])
		}
	} else {
		if !subset.FitsTuple(e.fn.Package.TypesInfo, exprs, e.fn.Signature.Results()) {
			return nil, fmt.Errorf("wrong return types")
		}
		parts, err := e.list(ctx, exprs)
		if err != nil {
			return nil, err
		}
		if len(parts) != e.fn.Signature.Results().Len() {
			return nil, fmt.Errorf("wrong return arity")
		}
		for _, part := range parts {
			values = append(values, part...)
		}
	}
	if len(values) != len(e.fn.Outputs) {
		return nil, fmt.Errorf("wrong result leaf count")
	}
	return values, ctx.Err()
}

func (e *Encoder) bindReturn(ctx context.Context, defs *bindings, exprs []ast.Expr) (string, error) {
	values, err := e.results(ctx, exprs)
	if err != nil {
		return "", err
	}
	if len(values) != len(e.Outputs) {
		return "", fmt.Errorf("wrong result leaf count")
	}
	var b strings.Builder
	var equal []string
	for i, s := range e.Outputs {
		if values[i].bits != s.Bits {
			return "", fmt.Errorf("wrong return sort")
		}
		b.WriteString(s.declaration(e.linear))
		equal = append(equal, "(= "+s.Name+" "+values[i].text+")")
	}
	if len(equal) != 0 {
		b.WriteString("(assert " + defs.wrap(conjunction(equal)) + ")\n")
	}
	return b.String(), ctx.Err()
}

// All RHS terms refer to the same old environment. Commit leaves in
// destination order so a later overlapping write wins.
func (e *Encoder) assign(ctx context.Context, lhs, rhs []ast.Expr) error {
	info := e.fn.Package.TypesInfo
	if call := subset.MakeSlice(rhs, info.Uses); call != nil {
		p, _ := subset.Destination(lhs[0], info)
		return e.allocate(ctx, p, call)
	}
	// Compute index operands before any assignments. The actual store
	// (and its bounds check) follows RHS evaluation, in destination order.
	var indices map[int]term
	for i, x := range lhs {
		if cell, ok := ast.Unparen(x).(*ast.IndexExpr); ok {
			j, err := e.expr(ctx, cell.Index, nil)
			if err != nil {
				return err
			}
			if indices == nil {
				indices = make(map[int]term)
			}
			indices[i] = e.defs.define(j)
		}
	}
	values, err := e.list(ctx, rhs)
	if err != nil {
		return err
	}
	if len(rhs) != 0 && len(values) != len(lhs) {
		return fmt.Errorf("wrong assignment arity")
	}
	for i, x := range lhs {
		if cell, ok := ast.Unparen(x).(*ast.IndexExpr); ok {
			if err := e.store(cell, indices[i], e.defs.define(values[i][0])); err != nil {
				return err
			}
			continue
		}
		p, t := subset.Destination(x, info)
		if p.Root == nil { // blank identifier
			continue
		}
		leaves, err := subset.Leaves(p, t)
		if err != nil {
			return err
		}
		if len(rhs) != 0 && len(values[i]) != len(leaves) {
			return fmt.Errorf("wrong assignment shape")
		}
		for j, leaf := range leaves {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(rhs) == 0 {
				e.names[leaf.Place] = e.zero(leaf.Kind)
			} else {
				e.names[leaf.Place] = e.defs.define(values[i][j])
			}
		}
	}
	return nil
}

func (e *Encoder) zero(k types.BasicKind) term {
	switch k {
	case types.String:
		v, _ := e.stringTerm("") // collectStrings always registers the zero value
		return v
	case types.Bool:
		return term{"false", 0}
	default:
		if e.linear {
			return term{"0", e.width}
		}
		return term{fmt.Sprintf("(_ bv0 %d)", e.width), e.width}
	}
}

// value flattens a Go value in declaration order. Literal keys only
// determine the source expression for each slot, never the slot order.
func (e *Encoder) value(ctx context.Context, x ast.Expr) ([]term, error) {
	return e.valueOf(ctx, x, nil)
}

func (e *Encoder) valueOf(ctx context.Context, x ast.Expr, c *contract.Condition) ([]term, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info := e.fn.Package.TypesInfo
	uses := info.Uses
	if c != nil {
		uses = c.Uses
	}
	t := e.typeOf(x, c)
	if t == nil {
		return nil, fmt.Errorf("untyped value")
	}
	if subset.Kind(t) != types.Invalid || subset.IsReference(t) || subset.IsNil(x, uses) {
		v, err := e.expr(ctx, x, c)
		return []term{v}, err
	}
	x = ast.Unparen(x)
	var values []term
	if call, ok := x.(*ast.CallExpr); ok {
		v, err := e.call(ctx, call)
		if err != nil {
			return nil, err
		}
		if len(v) != 1 {
			return nil, fmt.Errorf("expected one structure")
		}
		return v[0], nil
	}
	if lit, ok := x.(*ast.CompositeLit); ok {
		fields := t.Underlying().(*types.Struct)
		byName := make(map[string][]term, len(lit.Elts))
		for i, elem := range lit.Elts {
			name := fields.Field(i).Name()
			if kv, ok := elem.(*ast.KeyValueExpr); ok {
				name, elem = kv.Key.(*ast.Ident).Name, kv.Value
			}
			v, err := e.value(ctx, elem)
			if err != nil {
				return nil, err
			}
			byName[name] = v
		}
		for f := range fields.Fields() {
			if vs, ok := byName[f.Name()]; ok {
				values = append(values, vs...)
			} else {
				leaves, err := subset.Leaves(subset.Place{}, f.Type())
				if err != nil {
					return nil, err
				}
				for _, leaf := range leaves {
					values = append(values, e.zero(leaf.Kind))
				}
			}
		}
		return values, nil
	}
	p, _ := subset.Resolve(x, uses)
	if p.Root == nil {
		return e.project(ctx, x, c)
	}
	leaves, err := subset.Leaves(p, t)
	if err != nil {
		return nil, err
	}
	for _, leaf := range leaves {
		v, ok := e.names[leaf.Place]
		if !ok {
			return nil, fmt.Errorf("unbound field %s", leaf.Place.Path)
		}
		values = append(values, v)
	}
	return values, nil
}

func (e *Encoder) single(ctx context.Context, x ast.Expr, c *contract.Condition) (term, error) {
	parts, err := e.project(ctx, x, c)
	if err != nil {
		return term{}, err
	}
	if len(parts) != 1 {
		return term{}, fmt.Errorf("non-scalar projection")
	}
	return parts[0], nil
}

// Evaluate the receiver even if a projection has no scalar leaves.
func (e *Encoder) project(ctx context.Context, expr ast.Expr, c *contract.Condition) ([]term, error) {
	switch x := expr.(type) {
	case *ast.IndexExpr:
		return e.index(ctx, x, c)
	case *ast.StarExpr:
		ref, err := e.expr(ctx, x.X, c)
		if err != nil {
			return nil, err
		}
		return e.deref(ref, e.typeOf(x, c), x.Star)
	}
	x, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return nil, fmt.Errorf("unbound value %T", expr)
	}
	values, err := e.valueOf(ctx, x.X, c)
	if err != nil {
		return nil, err
	}
	t := e.typeOf(x.X, c)
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		t = ptr.Elem()
		values, err = e.deref(values[0], t, x.Sel.Pos())
		if err != nil {
			return nil, err
		}
	}
	uses := e.fn.Package.TypesInfo.Uses
	if c != nil {
		uses = c.Uses
	}
	fields := t.Underlying().(*types.Struct)
	start := 0
	for f := range fields.Fields() {
		leaves, err := subset.Leaves(subset.Place{}, f.Type())
		if err != nil {
			return nil, err
		}
		end := start + len(leaves)
		if f == uses[x.Sel] {
			return values[start:end], nil
		}
		start = end
	}
	return nil, fmt.Errorf("missing field %s", x.Sel.Name)
}
