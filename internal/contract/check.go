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
	Safe     Directive = "safe"
)

// Condition retains the original Parse tree. Types records the contract
// kind of scalar expressions (Int is mathematical, without machine bounds).
// GoTypes retains receiver and element types. Uses records signature
// variables, direct fields, imports, constants and predeclared objects.
type Condition struct {
	Directive Directive
	Expr      ast.Expr
	Types     map[ast.Expr]types.BasicKind
	GoTypes   map[ast.Expr]types.Type
	Uses      map[*ast.Ident]types.Object
}

// UsesBuiltinBool distinguishes the predeclared constants from parameters,
// results and package constants with the same spelling.
func (c *Condition) UsesBuiltinBool() bool {
	for _, obj := range c.Uses {
		if obj == types.Universe.Lookup("true") || obj == types.Universe.Lookup("false") {
			return true
		}
	}
	return false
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
			Types:   make(map[ast.Expr]types.BasicKind),
			GoTypes: make(map[ast.Expr]types.Type),
			Uses:    make(map[*ast.Ident]types.Object),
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
		case *types.Const, *types.PkgName, *types.Nil:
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
		c.GoTypes[id] = t
		c.Types[id] = subset.Kind(t)
	} else {
		var err error
		t, err = c.expr(n.X)
		if err != nil {
			return nil, err
		}
	}
	obj, index, _ := types.LookupFieldOrMethod(t, false, c.pkg, n.Sel.Name)
	field, ok := obj.(*types.Var)
	if !ok || !field.IsField() || len(index) != 1 || n.Sel.Name == "_" {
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
	return t, nil
}

func (c *checker) expr(e ast.Expr) (types.Type, error) {
	t, err := c.check(e)
	if err == nil {
		c.GoTypes[e] = t
		c.Types[e] = subset.Kind(t)
	}
	return t, err
}

func (c *checker) check(e ast.Expr) (types.Type, error) {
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
		return c.expr(n.X)
	case *ast.CallExpr:
		id, ok := ast.Unparen(n.Fun).(*ast.Ident)
		if !ok || len(n.Args) != 1 || id.Name != "len" || c.names[id.Name] != nil || c.results[id.Name] != nil {
			return nil, c.invalid(n, "expected built-in len with one slice")
		}
		_, obj := c.scope.LookupParent(id.Name, token.NoPos)
		if obj != types.Universe.Lookup("len") {
			return nil, c.invalid(id, "expected built-in len")
		}
		c.Uses[id] = obj
		t, err := c.expr(n.Args[0])
		if err != nil {
			return nil, err
		}
		if _, ok := t.Underlying().(*types.Slice); !ok {
			return nil, c.invalid(n.Args[0], "expected a slice")
		}
		return types.Typ[types.Int], nil
	case *ast.StarExpr:
		t, err := c.expr(n.X)
		if err != nil {
			return nil, err
		}
		ptr, ok := t.Underlying().(*types.Pointer)
		if !ok {
			return nil, c.invalid(n, "expected a pointer")
		}
		return ptr.Elem(), nil
	case *ast.IndexExpr:
		t, err := c.expr(n.X)
		if err != nil {
			return nil, err
		}
		s, ok := t.Underlying().(*types.Slice)
		if !ok {
			return nil, c.invalid(n.X, "expected a slice")
		}
		if _, err := c.expect(n.Index, types.Int); err != nil {
			return nil, err
		}
		return s.Elem(), nil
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
			// Only the predeclared object enables reference comparison. A
			// parameter or constant named nil still follows scalar typing.
			for _, side := range []ast.Expr{n.X, n.Y} {
				id, ok := ast.Unparen(side).(*ast.Ident)
				if !ok || id.Name != "nil" {
					continue
				}
				t, err := c.expr(side)
				if err != nil {
					return nil, err
				}
				if t != types.Typ[types.UntypedNil] || !subset.IsNil(side, c.Uses) {
					continue
				}
				other := n.X
				if side == other {
					other = n.Y
				}
				ref, err := c.expr(other)
				if err != nil {
					return nil, err
				}
				if !subset.IsReference(ref) {
					return nil, c.invalid(other, "expected a pointer or slice for comparison with nil")
				}
				return types.Typ[types.UntypedBool], nil
			}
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
