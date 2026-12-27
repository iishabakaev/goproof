// Package paths enumerates syntactic return paths in checked GoProof functions.
package paths

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"slices"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

type Branch struct {
	Cond  ast.Expr
	Taken bool // false requires the negation of Cond
}

// Path keeps the original statements before the return. Each IfStmt marks
// the next branch test, with its initializer already recorded as a step.
type Path struct {
	Steps    []ast.Stmt
	Branches []Branch // in execution order
	Return   *ast.ReturnStmt
}

// Walk visits every path of a Ready function, true branch first, without
// filtering by requires. Paths may be retained. Their AST nodes are shared
// with f and must not be modified. Only a nil error means complete traversal.
func Walk(ctx context.Context, f targets.Function, visit func(Path) error) error {
	if f.Status != targets.Ready || f.Decl == nil || f.Decl.Body == nil {
		return errors.New("paths: expected a checked function body")
	}
	w := walker{ctx: ctx, visit: visit, fills: f.Fills}
	return w.walk(f.Decl.Body.List, nil, nil, nil)
}

type walker struct {
	ctx   context.Context
	visit func(Path) error
	fills map[ast.Stmt]subset.Fill
}

// Both arms resume at the same remaining statements unless they return.
type continuation struct {
	list []ast.Stmt
	next *continuation
}

func (w walker) walk(list []ast.Stmt, rest *continuation, steps []ast.Stmt, branches []Branch) error {
	for {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if len(list) == 0 {
			if rest == nil {
				return errors.New("paths: checked body ended without return")
			}
			list, rest = rest.list, rest.next
			continue
		}
		stmt := list[0]
		list = list[1:]
		switch s := stmt.(type) {
		case *ast.ReturnStmt:
			if err := w.visit(Path{Steps: slices.Clone(steps), Branches: slices.Clone(branches), Return: s}); err != nil {
				return err
			}
			return w.ctx.Err()
		case *ast.AssignStmt, *ast.DeclStmt, *ast.ExprStmt:
			steps = append(steps, s)
		case *ast.ForStmt, *ast.RangeStmt:
			if _, checked := w.fills[s]; !checked {
				return errors.New("paths: unchecked loop")
			}
			steps = append(steps, s)
		case *ast.EmptyStmt:
		case *ast.BlockStmt:
			rest = &continuation{list, rest}
			list = s.List
		case *ast.IfStmt:
			if s.Cond == nil || s.Body == nil {
				return errors.New("paths: invalid checked if")
			}
			if s.Init != nil {
				if _, empty := s.Init.(*ast.EmptyStmt); !empty {
					steps = append(steps, s.Init)
				}
			}
			steps = append(steps, s)
			if err := w.walk(s.Body.List, &continuation{list, rest}, steps, append(branches, Branch{s.Cond, true})); err != nil {
				return err
			}
			branches = append(branches, Branch{s.Cond, false})
			if s.Else != nil {
				rest = &continuation{list, rest}
				list = []ast.Stmt{s.Else}
			}
		default:
			return fmt.Errorf("paths: unexpected statement %T", stmt)
		}
	}
}
