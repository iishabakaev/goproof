package subset

import (
	"fmt"
	"go/ast"
	"go/types"
)

// Place identifies storage by its declaring variable and a path of direct
// fields. A dot cannot occur in a Go identifier. The empty path is the root.
type Place struct {
	Root *types.Var
	Path string
}

func (p Place) Field(field *types.Var) Place {
	return Place{p.Root, p.Path + "." + field.Name()}
}

// Leaf is one scalar in depth-first declaration order.
type Leaf struct {
	Place Place
	Kind  types.BasicKind
	Ref   types.Type // pointer or slice if Kind == Reference
}

// Reference is an internal scalar handle. Zero denotes nil. Nonzero
// handles name immutable sources and may never be compared as addresses.
const Reference = types.UntypedNil

func IsReference(t types.Type) bool {
	if t == nil {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Slice:
		return true
	}
	return false
}

func IsNil(x ast.Expr, uses map[*ast.Ident]types.Object) bool {
	id, ok := ast.Unparen(x).(*ast.Ident)
	return ok && uses[id] == types.Universe.Lookup("nil")
}

func IsLen(x *ast.CallExpr, uses map[*ast.Ident]types.Object) bool {
	id, ok := ast.Unparen(x.Fun).(*ast.Ident)
	return ok && uses[id] == types.Universe.Lookup("len")
}

// MakeSlice recognizes the builtin, never an ordinary function named make.
func MakeSlice(rhs []ast.Expr, uses map[*ast.Ident]types.Object) *ast.CallExpr {
	if len(rhs) == 1 {
		if call, ok := ast.Unparen(rhs[0]).(*ast.CallExpr); ok {
			if id, ok := ast.Unparen(call.Fun).(*ast.Ident); ok && uses[id] == types.Universe.Lookup("make") {
				return call
			}
		}
	}
	return nil
}

// A direct storage path can only continue through a value field.
func receiverName(x ast.Expr) *ast.Ident {
	if sel, ok := ast.Unparen(x).(*ast.SelectorExpr); ok {
		return sel.Sel
	}
	return ast.Unparen(x).(*ast.Ident)
}

// Resolve reads a checked identifier or selector using its own tree's bindings.
// A qualified constant has no storage. Field selection never dereferences.
func Resolve(x ast.Expr, uses map[*ast.Ident]types.Object) (Place, *types.Const) {
	switch n := ast.Unparen(x).(type) {
	case *ast.Ident:
		switch obj := uses[n].(type) {
		case *types.Var:
			return Place{Root: obj}, nil
		case *types.Const:
			return Place{}, obj
		}
	case *ast.SelectorExpr:
		switch obj := uses[n.Sel].(type) {
		case *types.Const:
			return Place{}, obj
		case *types.Var:
			base, _ := Resolve(n.X, uses)
			if base.Root != nil && !IsReference(uses[receiverName(n.X)].Type()) {
				return base.Field(obj), nil
			}
		}
	}
	return Place{}, nil
}

// Kind classifies supported scalar types, including untyped constants.
// It does not determine assignment compatibility between named types.
func Kind(t types.Type) types.BasicKind {
	switch v := t.(type) {
	case *types.Basic:
	case *types.Named:
		if v.TypeParams().Len() != 0 {
			return types.Invalid
		}
	default:
		return types.Invalid
	}
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch b.Kind() {
		case types.Int, types.UntypedInt:
			return types.Int
		case types.Bool, types.UntypedBool:
			return types.Bool
		case types.String, types.UntypedString:
			return types.String
		}
	}
	return types.Invalid
}

// Count composite nodes too. Even a DAG with no scalar leaves can expand
// exponentially. Stop the entire check before emitting a partial domain.
const (
	maxNodes     = 4096
	maxDepth     = 64
	maxPathBytes = 1 << 20 // a long shared prefix is copied into every descendant
)

type layout struct {
	nodes, pathBytes int
	leaves           []Leaf
}

const unsupportedType = "нужны int, bool, string, определённые на них типы, структуры, указатели или срезы поддерживаемых значений"

func (l *layout) add(p Place, t types.Type, depth int) string {
	l.nodes++
	l.pathBytes += len(p.Path)
	if l.nodes > maxNodes || depth > maxDepth || l.pathBytes > maxPathBytes {
		return "превышен лимит развёртывания структуры"
	}
	if k := Kind(t); k != types.Invalid {
		l.leaves = append(l.leaves, Leaf{Place: p, Kind: k})
		return ""
	}
	// A named structure may contain inline structures. Such a field
	// can in turn be copied into a local variable.
	switch x := t.(type) {
	case *types.Named:
		if x.TypeParams().Len() != 0 {
			return unsupportedType
		}
	case *types.Struct, *types.Pointer, *types.Slice:
	default:
		return unsupportedType
	}
	if IsReference(t) {
		// Validate the entire target under the same expansion budget. Cycles
		// exceed maxDepth. Slice elements must still be pure value records.
		offset := len(l.leaves)
		var elem types.Type
		slice, isSlice := t.Underlying().(*types.Slice)
		if isSlice {
			elem = slice.Elem()
		} else {
			elem = t.Underlying().(*types.Pointer).Elem()
		}
		if reason := l.add(p, elem, depth+1); reason != "" {
			return reason
		}
		if isSlice {
			for _, leaf := range l.leaves[offset:] {
				if leaf.Kind == Reference {
					return "ссылки в элементах среза не поддерживаются"
				}
			}
		}
		l.leaves = append(l.leaves[:offset], Leaf{Place: p, Kind: Reference, Ref: t})
		return ""
	}
	fields, ok := t.Underlying().(*types.Struct)
	if !ok {
		return unsupportedType
	}
	for field := range fields.Fields() {
		if field.Embedded() || field.Name() == "_" {
			return "встроенные и безымянные поля не поддерживаются"
		}
		if reason := l.add(p.Field(field), field.Type(), depth+1); reason != "" {
			return reason
		}
	}
	return ""
}

// FunctionLayout retains the expansion budget across the signature and the body.
// Inputs and Outputs are ordered by variable, then by direct field recursively.
type FunctionLayout struct {
	Inputs, Outputs []Leaf
	Calls           []*ast.CallExpr // direct calls, including syntactically dead ones
	LocalSlices     bool
	Fills           map[ast.Stmt]Fill
	budget          layout
}

// Leaves expands checked storage, including a substructure on the LHS.
// It must only be used after the function-wide layout check succeeded.
func Leaves(p Place, t types.Type) ([]Leaf, error) {
	var l layout
	if reason := l.add(p, t, 0); reason != "" {
		return nil, fmt.Errorf("invalid checked layout: %s", reason)
	}
	return l.leaves, nil
}

// Destination handles both roles of a short declaration. Its type is not
// always recorded in Types. The blank identifier has no storage.
func Destination(x ast.Expr, info *types.Info) (Place, types.Type) {
	if id, ok := ast.Unparen(x).(*ast.Ident); ok {
		if id.Name == "_" {
			return Place{}, nil
		}
		if v, ok := info.Defs[id].(*types.Var); ok {
			return Place{Root: v}, v.Type()
		}
	}
	p, _ := Resolve(x, info.Uses)
	return p, info.TypeOf(x)
}

// Names converts a specification's declared names to assignment destinations.
func Names(spec *ast.ValueSpec) []ast.Expr {
	lhs := make([]ast.Expr, len(spec.Names))
	for i, id := range spec.Names {
		lhs[i] = id
	}
	return lhs
}

// FitsTuple checks argument and return lists at the value level. Only
// a sole multi-valued expression may occupy more than one position.
func FitsTuple(info *types.Info, exprs []ast.Expr, want *types.Tuple) bool {
	if len(exprs) == 1 {
		if got, ok := info.TypeOf(exprs[0]).(*types.Tuple); ok {
			if got.Len() != want.Len() {
				return false
			}
			for i := range got.Len() {
				if !types.AssignableTo(got.At(i).Type(), want.At(i).Type()) {
					return false
				}
			}
			return true
		}
	}
	if len(exprs) != want.Len() {
		return false
	}
	for i, x := range exprs {
		if t := info.TypeOf(x); t == nil || !types.AssignableTo(t, want.At(i).Type()) {
			return false
		}
	}
	return true
}
