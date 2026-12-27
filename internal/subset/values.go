package subset

import (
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

// Leaf is one scalar in parameter and depth-first declaration order.
type Leaf struct {
	Place Place
	Kind  types.BasicKind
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
			return base.Field(obj), nil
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
	inputs           []Leaf
}

const unsupportedType = "нужны int, bool, string, определённые на них типы или именованные структуры на входе"

func (l *layout) add(p Place, t types.Type, depth int) string {
	l.nodes++
	l.pathBytes += len(p.Path)
	if l.nodes > maxNodes || depth > maxDepth || l.pathBytes > maxPathBytes {
		return "превышен лимит развёртывания структуры"
	}
	if k := Kind(t); k != types.Invalid {
		l.inputs = append(l.inputs, Leaf{p, k})
		return ""
	}
	// Require a named parameter. Its direct fields may themselves have
	// inline struct types, which have the same finite value semantics.
	switch x := t.(type) {
	case *types.Named:
		if x.TypeParams().Len() != 0 {
			return unsupportedType
		}
	case *types.Struct:
		if depth == 0 {
			return unsupportedType
		}
	default:
		return unsupportedType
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
