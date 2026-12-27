package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"strconv"
	"strings"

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
	if !strings.HasPrefix(t.text, "(") {
		return t
	}
	name := "v" + strconv.Itoa(b.count)
	fmt.Fprintf(&b.prefix, "(let ((%s %s)) ", name, t.text)
	b.count++
	return term{name, t.bits}
}

func (b *bindings) wrap(expr string) string {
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
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	e.names = maps.Clone(e.names)
	for _, leaf := range e.fn.Outputs {
		e.names[leaf.Place] = e.zero(leaf.Kind)
	}
	var defs bindings
	var conditions []string
	guard = "true"
	for _, step := range p.Steps {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		switch s := step.(type) {
		case *ast.DeclStmt:
			for _, spec := range s.Decl.(*ast.GenDecl).Specs {
				vs := spec.(*ast.ValueSpec)
				if err := e.assign(ctx, &defs, subset.Names(vs), vs.Values); err != nil {
					return "", "", err
				}
			}
		case *ast.AssignStmt:
			if err := e.assign(ctx, &defs, s.Lhs, s.Rhs); err != nil {
				return "", "", err
			}
		case *ast.IfStmt:
			i := len(conditions)
			if i >= len(p.Branches) || p.Branches[i].Cond != s.Cond {
				return "", "", fmt.Errorf("inconsistent path branch")
			}
			test, err := e.Branch(ctx, s.Cond, p.Branches[i].Taken)
			if err != nil {
				return "", "", err
			}
			conditions = append(conditions, test)
			if len(conditions) == len(p.Branches) {
				guard = defs.wrap(conjunction(conditions))
			}
		case *ast.EmptyStmt:
		default:
			return "", "", fmt.Errorf("unexpected path step %T", step)
		}
	}
	if len(conditions) != len(p.Branches) || p.Return == nil {
		return "", "", fmt.Errorf("incomplete path")
	}
	bind, err = e.bindReturn(ctx, &defs, p.Return.Results)
	return guard, bind, err
}

func (e *Encoder) bindReturn(ctx context.Context, defs *bindings, exprs []ast.Expr) (string, error) {
	var values []term
	if len(exprs) == 0 {
		for _, leaf := range e.fn.Outputs {
			values = append(values, e.names[leaf.Place])
		}
	} else {
		if len(exprs) != e.fn.Signature.Results().Len() {
			return "", fmt.Errorf("wrong return arity")
		}
		for i, x := range exprs {
			if subset.Kind(e.fn.Package.TypesInfo.TypeOf(x)) != subset.Kind(e.fn.Signature.Results().At(i).Type()) {
				return "", fmt.Errorf("wrong return type")
			}
			terms, err := e.value(ctx, x)
			if err != nil {
				return "", err
			}
			values = append(values, terms...)
		}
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
func (e *Encoder) assign(ctx context.Context, defs *bindings, lhs, rhs []ast.Expr) error {
	info := e.fn.Package.TypesInfo
	values := make([][]term, len(lhs))
	for i, x := range rhs {
		v, err := e.value(ctx, x)
		if err != nil {
			return err
		}
		values[i] = v
	}
	for i, x := range lhs {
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
				e.names[leaf.Place] = defs.define(values[i][j])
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info := e.fn.Package.TypesInfo
	t := info.TypeOf(x)
	if subset.Kind(t) != types.Invalid {
		v, err := e.expr(ctx, x, nil)
		return []term{v}, err
	}
	x = ast.Unparen(x)
	var values []term
	if lit, ok := x.(*ast.CompositeLit); ok {
		fields := t.Underlying().(*types.Struct)
		byName := make(map[string]ast.Expr, len(lit.Elts))
		for i, elem := range lit.Elts {
			if kv, ok := elem.(*ast.KeyValueExpr); ok {
				byName[kv.Key.(*ast.Ident).Name] = kv.Value
			} else {
				byName[fields.Field(i).Name()] = elem
			}
		}
		for f := range fields.Fields() {
			if src := byName[f.Name()]; src != nil {
				vs, err := e.value(ctx, src)
				if err != nil {
					return nil, err
				}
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
	p, _ := subset.Resolve(x, info.Uses)
	if p.Root == nil {
		if sel, ok := x.(*ast.SelectorExpr); ok {
			return e.selection(ctx, sel)
		}
		return nil, fmt.Errorf("unbound structure %T", x)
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

// A selector rooted at a literal has no storage. Project its receiver's
// leaves, including a possibly empty range for a field with no scalars.
func (e *Encoder) selection(ctx context.Context, x *ast.SelectorExpr) ([]term, error) {
	values, err := e.value(ctx, x.X)
	if err != nil {
		return nil, err
	}
	info := e.fn.Package.TypesInfo
	fields := info.TypeOf(x.X).Underlying().(*types.Struct)
	start := 0
	for f := range fields.Fields() {
		leaves, err := subset.Leaves(subset.Place{}, f.Type())
		if err != nil {
			return nil, err
		}
		end := start + len(leaves)
		if f == info.Uses[x.Sel] {
			return values[start:end], nil
		}
		start = end
	}
	return nil, fmt.Errorf("missing field %s", x.Sel.Name)
}
