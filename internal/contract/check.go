package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/iishabakaev/goproof/internal/subset"
)

type Directive string

const (
	Requires Directive = "requires"
	Ensures  Directive = "ensures"
)

// Condition retains the original Parse tree. Types records the contract
// kind of scalar expressions (Int is mathematical, without machine bounds).
// Uses records signature variables, direct fields, imports and constants.
type Condition struct {
	Directive Directive
	Expr      ast.Expr
	Types     map[ast.Expr]types.BasicKind
	Uses      map[*ast.Ident]types.Object
}

// Check checks one parsed condition against a supported Go signature.
// Both kinds read parameters at entry. Ensures also binds every result
// variable to the corresponding return value.
func Check(expr ast.Expr, d Directive, sig *types.Signature, fset *token.FileSet) (*Condition, error) {
	return CheckInScope(expr, d, sig, fset, types.Universe)
}

// CheckInScope additionally resolves names in the declaring file, its
// package and the universe. Signature names shadow all three scopes.
func CheckInScope(expr ast.Expr, d Directive, sig *types.Signature, fset *token.FileSet, scope *types.Scope) (*Condition, error) {
	c := checker{
		scope: scope,
		Condition: Condition{
			Directive: d, Expr: expr,
			Types: make(map[ast.Expr]types.BasicKind),
			Uses:  make(map[*ast.Ident]types.Object),
		},
		fset:    fset,
		names:   make(map[string]*types.Var),
		results: make(map[string]*types.Var),
	}
	if d != Requires && d != Ensures {
		return nil, c.invalid(expr, "unknown directive %q", d)
	}
	for v := range sig.Params().Variables() {
		if v.Name() != "_" {
			c.names[v.Name()] = v
		}
	}
	for v := range sig.Results().Variables() {
		if v.Name() != "_" {
			c.results[v.Name()] = v
		}
		c.pkg = v.Pkg()
	}
	if _, err := c.expect(expr, types.Bool); err != nil {
		return nil, err
	}
	return &c.Condition, nil
}

type checker struct {
	Condition
	scope   *types.Scope
	fset    *token.FileSet
	names   map[string]*types.Var
	results map[string]*types.Var
	pkg     *types.Package
}

func (c *checker) invalid(e ast.Expr, format string, args ...any) error {
	return &Invalid{c.fset.PositionFor(e.Pos(), false), fmt.Sprintf(format, args...)}
}

func (c *checker) lookup(id *ast.Ident) (types.Object, error) {
	var obj types.Object
	if result := c.results[id.Name]; result != nil {
		if c.Directive == Requires {
			return nil, c.invalid(id, "result %q is unavailable in requires", id.Name)
		}
		obj = result
	} else if v := c.names[id.Name]; v != nil {
		obj = v
	} else {
		_, obj = c.scope.LookupParent(id.Name, token.NoPos)
		if obj == types.Universe.Lookup("iota") {
			obj = nil
		}
		switch obj.(type) {
		case nil:
			return nil, c.invalid(id, "unknown name %q", id.Name)
		case *types.Const, *types.PkgName:
		default:
			return nil, c.invalid(id, "%q is not a constant", id.Name)
		}
	}
	c.Uses[id] = obj
	return obj, nil
}

func (c *checker) selector(n *ast.SelectorExpr) (types.Type, error) {
	var t types.Type
	if id, ok := n.X.(*ast.Ident); ok {
		obj, err := c.lookup(id)
		if err != nil {
			return nil, err
		}
		if pkg, ok := obj.(*types.PkgName); ok {
			if pkg.Imported() == nil {
				return nil, c.invalid(id, "missing imported package %q", id.Name)
			}
			constant, ok := pkg.Imported().Scope().Lookup(n.Sel.Name).(*types.Const)
			if !ok || !constant.Exported() {
				return nil, c.invalid(n.Sel, "expected an exported constant %q", n.Sel.Name)
			}
			c.Uses[n.Sel] = constant
			return constant.Type(), nil
		}
		t = obj.Type()
	} else {
		var err error
		t, err = c.expr(n.X)
		if err != nil {
			return nil, err
		}
	}
	obj, index, indirect := types.LookupFieldOrMethod(t, false, c.pkg, n.Sel.Name)
	field, ok := obj.(*types.Var)
	if !ok || !field.IsField() || len(index) != 1 || indirect || n.Sel.Name == "_" {
		return nil, c.invalid(n.Sel, "unknown or inaccessible field %q", n.Sel.Name)
	}
	c.Uses[n.Sel] = field
	return field.Type(), nil
}

// Keep nominal types through operations, but impose no representability
// bound when combining an untyped integer with a typed one.
func (c *checker) expect(e ast.Expr, want types.BasicKind) (types.Type, error) {
	t, err := c.expr(e)
	if err != nil {
		return nil, err
	}
	k := subset.Kind(t)
	if k == types.Invalid {
		return nil, c.invalid(e, "expected a supported scalar, got %s", t)
	}
	if want != types.Invalid && want != k {
		return nil, c.invalid(e, "expected %s, got %s", types.Typ[want], types.Typ[k])
	}
	c.Types[e] = k
	return t, nil
}

func (c *checker) expr(e ast.Expr) (types.Type, error) {
	switch n := e.(type) {
	case *ast.BasicLit:
		if n.Kind == token.STRING {
			return types.Typ[types.UntypedString], nil
		}
		return types.Typ[types.UntypedInt], nil
	case *ast.Ident:
		obj, err := c.lookup(n)
		if err != nil {
			return nil, err
		}
		if _, ok := obj.(*types.PkgName); ok {
			return nil, c.invalid(n, "expected a value, got package %q", n.Name)
		}
		return obj.Type(), nil
	case *ast.SelectorExpr:
		return c.selector(n)
	case *ast.ParenExpr:
		t, err := c.expr(n.X)
		if err == nil {
			c.Types[n.X] = subset.Kind(t)
		}
		return t, err
	case *ast.UnaryExpr:
		k := types.Int
		if n.Op == token.NOT {
			k = types.Bool
		}
		return c.expect(n.X, k)
	case *ast.BinaryExpr:
		operand := types.Int
		switch n.Op {
		case token.ADD, token.SUB, token.LSS, token.LEQ, token.GTR, token.GEQ:
		case token.LAND, token.LOR:
			operand = types.Bool
		case token.EQL, token.NEQ:
			operand = types.Invalid
		default:
			return nil, c.invalid(n, "unsupported operator %s", n.Op)
		}
		left, err := c.expect(n.X, operand)
		if err != nil {
			return nil, err
		}
		right, err := c.expect(n.Y, c.Types[n.X])
		if err != nil {
			return nil, err
		}
		if untyped(left) {
			left = right
		} else if !untyped(right) && !types.Identical(left, right) {
			return nil, c.invalid(n.Y, "incompatible types %s and %s", left, right)
		}
		switch n.Op {
		case token.ADD, token.SUB, token.LAND, token.LOR:
			return left, nil
		default:
			return types.Typ[types.UntypedBool], nil
		}
	}
	return nil, c.invalid(e, "unsupported expression")
}

func untyped(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&types.IsUntyped != 0
}
