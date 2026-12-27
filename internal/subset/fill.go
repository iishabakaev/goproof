package subset

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
)

// AllocationLimit is a sufficient bound in elements, independent of the
// runtime's address space and allocator. Divide first to avoid overflow.
// Running out of physical memory is outside the model.
func AllocationLimit(sizes types.Sizes) int64 {
	return math.MaxInt32 / sizes.Sizeof(types.Typ[types.Int])
}

// Go checks the representability of a constant make length as int, even
// for a typed integer constant. Fold it as a whole, without admitting
// calls (including unsafe.Sizeof) or new runtime operations.
func constantLength(x ast.Expr, info *types.Info) bool {
	if v := info.Types[x].Value; v == nil || v.Kind() != constant.Int {
		return false
	}
	for node := range ast.Preorder(x) {
		switch node.(type) {
		case *ast.BasicLit, *ast.Ident, *ast.SelectorExpr, *ast.ParenExpr, *ast.UnaryExpr, *ast.BinaryExpr:
		default:
			return false
		}
	}
	return true
}

// LocalOp distinguishes path-local events from input observations.
type LocalOp string

const (
	Allocate  LocalOp = "make"
	Load      LocalOp = "load"
	Store     LocalOp = "store"
	LoopStore LocalOp = "loop store"
)

// Fill describes a single store per iteration. A nil Bound means range or
// len of the destination. A nonzero Shift is for diagnosing a bad store only.
type Fill struct {
	Counter *ast.Ident
	Bound   ast.Expr
	Target  *ast.IndexExpr
	Value   ast.Expr
	Shift   int
}

func checkFill(stmt ast.Stmt, info *types.Info) (Fill, bool) {
	var f Fill
	var body *ast.BlockStmt
	var source ast.Expr
	object := func(x ast.Expr) types.Object {
		id, _ := ast.Unparen(x).(*ast.Ident)
		return info.Uses[id]
	}
	literal := func(x ast.Expr, value string) bool {
		n, ok := ast.Unparen(x).(*ast.BasicLit)
		return ok && n.Kind == token.INT && n.Value == value
	}
	switch s := stmt.(type) {
	case *ast.RangeStmt:
		if s.Tok != token.DEFINE || s.Value != nil {
			return f, false
		}
		f.Counter, _ = s.Key.(*ast.Ident)
		body, source = s.Body, s.X
	case *ast.ForStmt:
		init, _ := s.Init.(*ast.AssignStmt)
		cond, _ := ast.Unparen(s.Cond).(*ast.BinaryExpr)
		post, _ := s.Post.(*ast.IncDecStmt)
		if init == nil || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 || !literal(init.Rhs[0], "0") ||
			cond == nil || cond.Op != token.LSS || post == nil || post.Tok != token.INC {
			return f, false
		}
		f.Counter, _ = init.Lhs[0].(*ast.Ident)
		counter := info.Defs[f.Counter]
		if object(cond.X) != counter || object(post.X) != counter {
			return f, false
		}
		body = s.Body
		if call, ok := ast.Unparen(cond.Y).(*ast.CallExpr); ok && IsLen(call, info.Uses) && len(call.Args) == 1 {
			source = call.Args[0]
		} else if id, ok := ast.Unparen(cond.Y).(*ast.Ident); ok && object(id) != counter && Kind(info.TypeOf(id)) == types.Int {
			f.Bound = cond.Y
		} else {
			return f, false
		}
	default:
		return f, false
	}
	counter, _ := info.Defs[f.Counter].(*types.Var)
	if counter == nil || counter.Type() != types.Typ[types.Int] || f.Counter.Name == "_" || len(body.List) != 1 {
		return f, false
	}
	store, _ := body.List[0].(*ast.AssignStmt)
	if store == nil || store.Tok != token.ASSIGN || len(store.Lhs) != 1 || len(store.Rhs) != 1 {
		return f, false
	}
	f.Target, _ = ast.Unparen(store.Lhs[0]).(*ast.IndexExpr)
	if f.Target == nil || source != nil && object(source) != object(f.Target.X) {
		return f, false
	}
	index := f.Target.Index
	if object(index) != counter {
		op, ok := ast.Unparen(index).(*ast.BinaryExpr)
		if !ok || object(op.X) != counter || !literal(op.Y, "1") || op.Op != token.ADD && op.Op != token.SUB {
			return f, false
		}
		f.Shift = 1
		if op.Op == token.SUB {
			f.Shift = -1
		}
	}
	f.Value = store.Rhs[0]
	return f, totalInteger(f.Value, info)
}

// The regular body visitor also checks scope, types and syntax. Here require
// total, side-effect-free operations on scalars fixed throughout the loop
// (apart from the counter). In particular no indirect or element reads.
func totalInteger(x ast.Expr, info *types.Info) bool {
	switch n := ast.Unparen(x).(type) {
	case *ast.Ident, *ast.SelectorExpr:
		p, c := Resolve(n, info.Uses)
		return (p.Root != nil || c != nil) && Kind(info.TypeOf(n)) == types.Int
	case *ast.BasicLit:
		return n.Kind == token.INT
	case *ast.UnaryExpr:
		return n.Op == token.SUB && totalInteger(n.X, info)
	case *ast.BinaryExpr:
		return (n.Op == token.ADD || n.Op == token.SUB) && totalInteger(n.X, info) && totalInteger(n.Y, info)
	}
	return false
}
