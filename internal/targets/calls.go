package targets

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// Calls and Callee share the collection's read-only typed source. The
// existence of an edge says nothing about the success of its proof.
func (f Function) Calls() []*ast.CallExpr { return f.calls }

func (f Function) Callee(x *ast.CallExpr) *Function { return f.callees[x] }

// Resolve only declarations selected by this driver. Keep the nodes
// independent of the order (or a later permutation) of the report slice.
func link(functions []Function) {
	if !slices.ContainsFunc(functions, func(f Function) bool { return len(f.calls) != 0 }) {
		return
	}
	nodes := slices.Clone(functions)
	byObject := make(map[*types.Func]int)
	for i, f := range functions {
		byObject[f.Package.TypesInfo.Defs[f.Decl.Name].(*types.Func)] = i
	}
	for i := range nodes {
		f := &nodes[i]
		if len(f.calls) == 0 {
			continue
		}
		f.callees = make(map[*ast.CallExpr]*Function, len(f.calls))
		for _, x := range f.calls {
			id := ast.Unparen(x.Fun).(*ast.Ident)
			j, found := byObject[f.Package.TypesInfo.Uses[id].(*types.Func)]
			if !found || functions[j].Status != Ready || functions[j].localSlices {
				reason := "not in selected files"
				if found && functions[j].localSlices {
					reason = "calls to functions allocating slices are unsupported"
				} else if found {
					reason = string(functions[j].Status)
				}
				f.Status = Unknown
				f.Diagnostics = []Diagnostic{{f.Package.Path, f.Package.FileSet.PositionFor(x.Pos(), false),
					"call " + id.Name + ": " + reason}}
				break
			}
			f.callees[x] = &nodes[j]
		}
	}
	copy(functions, nodes)
}

// CallError keeps the physical call location separate from the caller's
// goals, even when a //line directive changes the apparent source file.
type CallError struct {
	Position token.Position
	Message  string
	Cause    error // solver failure or interruption, nil for an open obligation
}

func (e *CallError) Error() string { return e.Position.String() + ": " + e.Message }
func (e *CallError) Unwrap() error { return e.Cause }

func (f Function) CallError(x *ast.CallExpr, reason string) *CallError {
	return &CallError{Position: f.Package.FileSet.PositionFor(x.Pos(), false),
		Message: fmt.Sprintf("call %s: %s", ast.Unparen(x.Fun).(*ast.Ident).Name, reason)}
}

// CallBudget bounds expansion per root, including repeated calls, argument
// evaluation and (for symbolic execution) each syntactic path traversed.
type CallBudget struct {
	depth, calls int
}

func (b *CallBudget) Enter(f Function, x *ast.CallExpr) error {
	const maxDepth, maxCalls = 32, 1024
	if b.depth >= maxDepth {
		return f.CallError(x, fmt.Sprintf("call depth limit %d", maxDepth))
	}
	if b.calls >= maxCalls {
		return f.CallError(x, fmt.Sprintf("call expansion limit %d", maxCalls))
	}
	b.calls++
	b.depth++
	return nil
}

func (b *CallBudget) Leave() { b.depth-- }
