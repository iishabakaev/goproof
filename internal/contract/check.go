package contract

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type Directive string

const (
	Requires Directive = "requires"
	Ensures  Directive = "ensures"
)

// Condition retains the original Parse tree. Types records the contract
// kind of every expression (Int is mathematical, without machine bounds).
// Uses maps each name to its signature variable or predeclared boolean.
type Condition struct {
	Directive Directive
	Expr      ast.Expr
	Types     map[ast.Expr]types.BasicKind
	Uses      map[*ast.Ident]types.Object
}

// Check checks one parsed condition against a supported Go signature.
// Requires reads parameters at entry. Ensures reads them at exit and
// binds the result variable to the actual return value.
func Check(expr ast.Expr, d Directive, sig *types.Signature, fset *token.FileSet) (*Condition, error) {
	c := checker{
		Condition: Condition{
			Directive: d, Expr: expr,
			Types: make(map[ast.Expr]types.BasicKind),
			Uses:  make(map[*ast.Ident]types.Object),
		},
		fset:  fset,
		names: make(map[string]*types.Var),
	}
	if d != Requires && d != Ensures {
		return nil, c.invalid(expr, "unknown directive %q", d)
	}
	for v := range sig.Params().Variables() {
		if v.Name() != "_" {
			c.names[v.Name()] = v
		}
	}
	if sig.Results().Len() == 1 {
		c.result = sig.Results().At(0)
	}
	if err := c.expect(expr, types.Bool); err != nil {
		return nil, err
	}
	return &c.Condition, nil
}

type checker struct {
	Condition
	fset   *token.FileSet
	names  map[string]*types.Var
	result *types.Var
}

func (c *checker) invalid(e ast.Expr, format string, args ...any) error {
	return &Invalid{c.fset.PositionFor(e.Pos(), false), fmt.Sprintf(format, args...)}
}

// A want of types.Invalid leaves the kind unconstrained.
func (c *checker) expect(e ast.Expr, want types.BasicKind) error {
	switch n := e.(type) {
	case *ast.BasicLit:
		c.Types[e] = types.Int
	case *ast.Ident:
		v := c.names[n.Name]
		if c.result != nil && n.Name != "_" && n.Name == c.result.Name() {
			if c.Directive == Requires {
				return c.invalid(n, "result %q is unavailable in requires", n.Name)
			}
			v = c.result
		}
		if v == nil {
			if n.Name != "true" && n.Name != "false" {
				return c.invalid(n, "unknown name %q", n.Name)
			}
			c.Uses[n] = types.Universe.Lookup(n.Name)
			c.Types[e] = types.Bool
			break
		}
		switch types.Unalias(v.Type()) {
		case types.Typ[types.Int]:
			c.Types[e] = types.Int
		case types.Typ[types.Bool]:
			c.Types[e] = types.Bool
		default:
			return fmt.Errorf("unsupported signature type %s", v.Type())
		}
		c.Uses[n] = v
	case *ast.ParenExpr:
		if err := c.expect(n.X, types.Invalid); err != nil {
			return err
		}
		c.Types[e] = c.Types[n.X]
	case *ast.UnaryExpr:
		kind := types.Int
		if n.Op == token.NOT {
			kind = types.Bool
		}
		if err := c.expect(n.X, kind); err != nil {
			return err
		}
		c.Types[e] = kind
	case *ast.BinaryExpr:
		operand, result := types.Int, types.Bool
		switch n.Op {
		case token.ADD, token.SUB:
			result = types.Int
		case token.LSS, token.LEQ, token.GTR, token.GEQ:
		case token.LAND, token.LOR:
			operand = types.Bool
		case token.EQL, token.NEQ:
			operand = types.Invalid
		default:
			return c.invalid(n, "unsupported operator %s", n.Op)
		}
		if err := c.expect(n.X, operand); err != nil {
			return err
		}
		if err := c.expect(n.Y, c.Types[n.X]); err != nil {
			return err
		}
		c.Types[e] = result
	default:
		return c.invalid(e, "unsupported expression")
	}
	if got := c.Types[e]; want != types.Invalid && got != want {
		return c.invalid(e, "expected %s, got %s", types.Typ[want], types.Typ[got])
	}
	return nil
}
