// Package subset checks which type-checked Go functions GoProof can analyze.
package subset

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"
)

// Unknown describes the first unsupported construct in a function.
type Unknown struct {
	Position token.Position
	Reason   string
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// Check returns nil for a supported, successfully type-checked Go function.
func Check(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) *Unknown {
	if _, issue := Signature(fn, info, fset); issue != nil {
		return issue
	}
	return Body(fn, info, fset)
}

// Signature returns all input leaves or rejects the whole signature.
func Signature(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) ([]Leaf, *Unknown) {
	reject := func(pos token.Pos, reason string) *Unknown {
		return &Unknown{fset.PositionFor(pos, false), reason}
	}
	if fn.Recv != nil {
		return nil, reject(fn.Recv.Pos(), "методы не поддерживаются")
	}
	if fn.Type.TypeParams != nil {
		return nil, reject(fn.Type.TypeParams.Pos(), "параметры типов не поддерживаются")
	}
	if fn.Type.Results.NumFields() != 1 {
		return nil, reject(fn.Name.Pos(), "нужен один результат")
	}

	var l layout
	for _, fields := range []*ast.FieldList{fn.Type.Params, fn.Type.Results} {
		for _, field := range fields.List {
			if _, ok := field.Type.(*ast.Ellipsis); ok {
				return nil, reject(field.Type.Pos(), "вариативные параметры не поддерживаются")
			}
			if len(field.Names) == 0 {
				return nil, reject(field.Pos(), "у параметра или результата нет имени")
			}
			for _, name := range field.Names {
				if name.Name == "_" {
					return nil, reject(name.Pos(), "имя параметра или результата не может быть _")
				}
				v, ok := info.Defs[name].(*types.Var)
				if !ok {
					return nil, reject(name.Pos(), "нет информации о типе")
				}
				if fields == fn.Type.Params {
					if reason := l.add(Place{Root: v}, v.Type(), 0); reason != "" {
						return nil, reject(field.Type.Pos(), reason)
					}
				} else if Kind(v.Type()) == types.Invalid {
					return nil, reject(field.Type.Pos(), unsupportedType)
				}
			}
		}
	}

	return l.inputs, nil
}

// Body checks all syntax, including unreachable code and folded operands.
// Call after Signature with Uses, Types and Selections from the same tree.
func Body(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) *Unknown {
	reject := func(pos token.Pos, reason string) *Unknown {
		return &Unknown{fset.PositionFor(pos, false), reason}
	}
	if fn.Body == nil {
		return reject(fn.Name.Pos(), "нет тела функции")
	}
	inputs := make(map[types.Object]bool)
	for _, field := range fn.Type.Params.List {
		for _, id := range field.Names {
			inputs[info.Defs[id]] = true
		}
	}
	result := info.Defs[fn.Type.Results.List[0].Names[0]]
	var issue *Unknown
	// Walk syntax even in dead branches and constant expressions.
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if issue != nil {
			return false
		}
		switch n := node.(type) {
		case nil, *ast.BlockStmt, *ast.ParenExpr:
		case *ast.IfStmt:
			if n.Init != nil {
				issue = reject(n.Init.Pos(), "инициализатор if не поддерживается")
			}
		case *ast.ReturnStmt:
			if len(n.Results) != 1 {
				issue = reject(n.Pos(), "нужен явный return с одним выражением")
			}
		case *ast.SelectorExpr:
			if sel := info.Selections[n]; sel != nil {
				if sel.Kind() != types.FieldVal || sel.Indirect() || len(sel.Index()) != 1 || sel.Obj() != info.Uses[n.Sel] {
					issue = reject(n.Sel.Pos(), "нужно прямое поле структуры")
				}
			} else {
				// In a qualified name X is a package, not an expression.
				c, ok := info.Uses[n.Sel].(*types.Const)
				if !ok || Kind(c.Type()) == types.Invalid {
					issue = reject(n.Sel.Pos(), "нужна скалярная константа пакета")
				}
				return false
			}
		case *ast.Ident:
			obj := info.Uses[n]
			v, _ := obj.(*types.Var)
			c, _ := obj.(*types.Const)
			switch {
			case obj == result:
				issue = reject(n.Pos(), "чтение результата не поддерживается")
			case inputs[obj], v != nil && v.IsField(), c != nil && Kind(c.Type()) != types.Invalid:
			default:
				issue = reject(n.Pos(), "недопустимое имя "+n.Name)
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING && (n.Kind != token.INT || !decimal.MatchString(n.Value)) {
				issue = reject(n.Pos(), "нужно десятичное целое без разделителей и ведущих нулей")
			}
		case *ast.UnaryExpr:
			if n.Op != token.SUB && n.Op != token.NOT {
				issue = reject(n.OpPos, "недопустимый унарный оператор "+n.Op.String())
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.ADD, token.SUB, token.LSS, token.LEQ, token.GTR, token.GEQ:
				if Kind(info.TypeOf(n.X)) != types.Int {
					issue = reject(n.OpPos, "оператор "+n.Op.String()+" допустим только для int")
				}
			case token.EQL, token.NEQ:
				if t := info.TypeOf(n.X); t != nil {
					if _, ok := t.Underlying().(*types.Struct); ok {
						issue = reject(n.OpPos, "сравнение структур не поддерживается")
					}
				}
			case token.LAND, token.LOR:
			default:
				issue = reject(n.OpPos, "недопустимый бинарный оператор "+n.Op.String())
			}
		case *ast.ExprStmt:
			issue = reject(n.Pos(), "отдельные вызовы и выражения не поддерживаются")
		case *ast.CallExpr:
			issue = reject(n.Pos(), "вызовы и преобразования не поддерживаются")
		case *ast.AssignStmt:
			issue = reject(n.TokPos, "присваивания и короткие объявления не поддерживаются")
		case *ast.DeclStmt:
			issue = reject(n.Pos(), "локальные объявления не поддерживаются")
		case *ast.ForStmt, *ast.RangeStmt:
			issue = reject(n.Pos(), "циклы не поддерживаются")
		case *ast.DeferStmt:
			issue = reject(n.Pos(), "defer не поддерживается")
		default:
			issue = reject(n.Pos(), fmt.Sprintf("неподдерживаемая конструкция %T", n))
		}
		return issue == nil
	})
	return issue
}

// FirstSelectorCall finds the first method or package function called by
// selector in source order. In x.F().G(), preorder visits the call to G first.
func FirstSelectorCall(body *ast.BlockStmt, info *types.Info) *ast.Ident {
	if body == nil || info == nil {
		return nil
	}
	var first *ast.Ident
	for node := range ast.Preorder(body) {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			continue
		}
		fun := ast.Unparen(call.Fun)
		switch inst := fun.(type) {
		case *ast.IndexExpr:
			fun = ast.Unparen(inst.X)
		case *ast.IndexListExpr:
			fun = ast.Unparen(inst.X)
		}
		sel, ok := fun.(*ast.SelectorExpr)
		if !ok {
			continue
		}
		// Uses also records qualified names. Exclude conversions and fields.
		if _, ok := info.Uses[sel.Sel].(*types.Func); ok && (first == nil || sel.Sel.Pos() < first.Pos()) {
			first = sel.Sel
		}
	}
	return first
}
