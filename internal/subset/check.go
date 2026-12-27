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

func (u *Unknown) Error() string { return u.Position.String() + ": " + u.Reason }

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

// Check returns nil for a supported, successfully type-checked Go function.
func Check(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) *Unknown {
	l, issue := Signature(fn, info, fset)
	if issue != nil {
		return issue
	}
	return l.Body(fn, info, fset)
}

// Signature returns input and result layouts or rejects the whole signature.
func Signature(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) (*FunctionLayout, *Unknown) {
	reject := func(pos token.Pos, reason string) *Unknown {
		return &Unknown{fset.PositionFor(pos, false), reason}
	}
	if fn.Recv != nil {
		return nil, reject(fn.Recv.Pos(), "методы не поддерживаются")
	}
	if fn.Type.TypeParams != nil {
		return nil, reject(fn.Type.TypeParams.Pos(), "параметры типов не поддерживаются")
	}
	if fn.Type.Results.NumFields() == 0 {
		return nil, reject(fn.Name.Pos(), "нужен хотя бы один результат")
	}

	var l FunctionLayout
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
				reason := unsupportedType
				if _, anonymous := v.Type().(*types.Struct); !anonymous {
					reason = l.budget.add(Place{Root: v}, v.Type(), 0)
				}
				if reason != "" {
					if reason == unsupportedType && fields == fn.Type.Params {
						reason += " на входе"
					}
					return nil, reject(field.Type.Pos(), reason)
				}
			}
		}
		if fields == fn.Type.Params {
			l.Inputs = l.budget.leaves
		} else {
			l.Outputs = l.budget.leaves
		}
		l.budget.leaves = nil
	}
	return &l, nil
}

// Body checks all syntax, including unreachable code and folded operands.
// Call after Signature with Uses, Types and Selections from the same tree.
func (l *FunctionLayout) Body(fn *ast.FuncDecl, info *types.Info, fset *token.FileSet) *Unknown {
	reject := func(pos token.Pos, reason string) *Unknown {
		return &Unknown{fset.PositionFor(pos, false), reason}
	}
	if fn.Body == nil {
		return reject(fn.Name.Pos(), "нет тела функции")
	}
	locals := make(map[types.Object]bool)
	for _, group := range []*ast.FieldList{fn.Type.Params, fn.Type.Results} {
		for _, field := range group.List {
			for _, id := range field.Names {
				locals[info.Defs[id]] = true
			}
		}
	}
	var issue *Unknown
	declare := func(id *ast.Ident) {
		v, ok := info.Defs[id].(*types.Var)
		if !ok {
			issue = reject(id.Pos(), "нет информации о переменной")
			return
		}
		if reason := l.budget.add(Place{Root: v}, v.Type(), 0); reason != "" {
			issue = reject(id.Pos(), reason)
			return
		}
		locals[v] = true
	}
	// Type names and literal keys are not variable reads. Visit just the
	// value expressions, including discarded and statically dead ones.
	var visit func(ast.Node) bool
	// A fresh header can only be used directly for indexing, len, a nil
	// test or a checked loop. Reject all other uses, including writes to
	// the header and copies into aggregates, even in unreachable code.
	owners := make(map[types.Object]bool)
	owned := func(x ast.Expr) bool {
		id, ok := ast.Unparen(x).(*ast.Ident)
		return ok && owners[info.Uses[id]]
	}
	initializers := func(lhs, rhs []ast.Expr) {
		if call := MakeSlice(rhs, info.Uses); call != nil {
			id, _ := ast.Unparen(lhs[0]).(*ast.Ident)
			s, _ := info.TypeOf(call).(*types.Slice)
			if len(lhs) != 1 || id == nil || id.Name != "_" && info.Defs[id] == nil ||
				s == nil || s.Elem() != types.Typ[types.Int] || len(call.Args) != 2 {
				issue = reject(call.Pos(), "нужно объявление локального среза make([]int, n) с длиной int")
				return
			}
			length := call.Args[1]
			if !constantLength(length, info) {
				if Kind(info.TypeOf(length)) != types.Int {
					issue = reject(length.Pos(), "нужна длина типа int или целая константа")
					return
				}
				ast.Inspect(length, visit)
			}
			if id.Name != "_" {
				owners[info.Defs[id]] = true
			}
			l.LocalSlices = true
			return
		}
		for _, x := range rhs {
			ast.Inspect(x, visit)
		}
	}
	visit = func(node ast.Node) bool {
		if issue != nil {
			return false
		}
		switch n := node.(type) {
		case nil, *ast.BlockStmt, *ast.ParenExpr, *ast.IfStmt, *ast.ReturnStmt, *ast.EmptyStmt:
		case *ast.DeclStmt:
			decl, ok := n.Decl.(*ast.GenDecl)
			if !ok || decl.Tok != token.VAR {
				issue = reject(n.Pos(), "поддерживаются только объявления var")
				return false
			}
			for _, spec := range decl.Specs {
				vs := spec.(*ast.ValueSpec)
				for _, id := range vs.Names {
					declare(id)
					if issue != nil {
						return false
					}
				}
				initializers(Names(vs), vs.Values)
				if issue != nil {
					return false
				}
			}
			return false
		case *ast.AssignStmt:
			if n.Tok != token.ASSIGN && n.Tok != token.DEFINE {
				issue = reject(n.TokPos, "нужно = или :=")
				return false
			}
			for _, x := range n.Lhs {
				id, _ := ast.Unparen(x).(*ast.Ident)
				cell, _ := ast.Unparen(x).(*ast.IndexExpr)
				switch {
				case n.Tok == token.DEFINE && info.Defs[id] != nil:
					declare(id)
				case id != nil && id.Name == "_":
				case cell != nil && owned(cell.X):
					ast.Inspect(cell, visit)
				default:
					if p, _ := Resolve(x, info.Uses); p.Root == nil {
						issue = reject(x.Pos(), "запись через указатель или индекс не поддерживается")
						return false
					}
					ast.Inspect(x, visit)
				}
				if issue != nil {
					return false
				}
			}
			initializers(n.Lhs, n.Rhs)
			return false
		case *ast.CompositeLit:
			t := info.TypeOf(n)
			if reason := l.budget.add(Place{}, t, 0); reason != "" {
				issue = reject(n.Pos(), reason)
				return false
			}
			fields, ok := t.Underlying().(*types.Struct)
			if !ok {
				issue = reject(n.Pos(), "нужен литерал структуры")
				return false
			}
			for i, x := range n.Elts {
				field := fields.Field(i)
				if kv, ok := x.(*ast.KeyValueExpr); ok {
					key, _ := kv.Key.(*ast.Ident)
					v, _ := info.Uses[key].(*types.Var)
					if key == nil || v == nil || v.Name() != key.Name || !directField(fields, info.Defs[fn.Name].Pkg(), v) {
						issue = reject(kv.Key.Pos(), "недоступное поле литерала")
						return false
					}
					field, x = v, kv.Value
				}
				if valueType := info.TypeOf(x); valueType == nil || !types.AssignableTo(valueType, field.Type()) {
					issue = reject(x.Pos(), "несовместимое значение поля")
					return false
				}
				ast.Inspect(x, visit)
				if issue != nil {
					return false
				}
			}
			return false
		case *ast.SelectorExpr:
			if sel := info.Selections[n]; sel != nil {
				if sel.Kind() != types.FieldVal || len(sel.Index()) != 1 || sel.Obj() != info.Uses[n.Sel] {
					issue = reject(n.Sel.Pos(), "нужно прямое поле структуры")
					return false
				}
				ast.Inspect(n.X, visit)
			} else {
				c, ok := info.Uses[n.Sel].(*types.Const)
				if !ok || Kind(c.Type()) == types.Invalid {
					issue = reject(n.Sel.Pos(), "нужна скалярная константа пакета")
				}
			}
			return false
		case *ast.Ident:
			obj := info.Uses[n]
			if owners[obj] {
				issue = reject(n.Pos(), "копирование или замена локального среза не поддерживается")
				return false
			}
			c, _ := obj.(*types.Const)
			if !IsNil(n, info.Uses) && !locals[obj] && (c == nil || Kind(c.Type()) == types.Invalid) {
				issue = reject(n.Pos(), "недопустимое имя "+n.Name)
			}
		case *ast.BasicLit:
			if n.Kind != token.STRING && (n.Kind != token.INT || !decimal.MatchString(n.Value)) {
				issue = reject(n.Pos(), "нужно десятичное целое без разделителей и ведущих нулей")
			}
		case *ast.StarExpr:
			if _, ok := info.TypeOf(n.X).Underlying().(*types.Pointer); !ok {
				issue = reject(n.Pos(), "нужен указатель")
			}
		case *ast.IndexExpr:
			if _, ok := info.TypeOf(n.X).Underlying().(*types.Slice); !ok || Kind(info.TypeOf(n.Index)) != types.Int {
				issue = reject(n.Pos(), "нужен срез с индексом int")
			} else if owned(n.X) {
				ast.Inspect(n.Index, visit)
				return false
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
				if owned(n.X) && IsNil(n.Y, info.Uses) || owned(n.Y) && IsNil(n.X, info.Uses) {
					return false
				}
				if (IsReference(info.TypeOf(n.X)) || IsReference(info.TypeOf(n.Y))) && !IsNil(n.X, info.Uses) && !IsNil(n.Y, info.Uses) {
					issue = reject(n.OpPos, "допустимо только сравнение с nil")
				} else if t := info.TypeOf(n.X); t != nil {
					if _, ok := t.Underlying().(*types.Struct); ok {
						issue = reject(n.OpPos, "сравнение структур не поддерживается")
					}
				}
			case token.LAND, token.LOR:
			default:
				issue = reject(n.OpPos, "недопустимый бинарный оператор "+n.Op.String())
			}
		case *ast.ExprStmt:
			if _, ok := ast.Unparen(n.X).(*ast.CallExpr); !ok {
				issue = reject(n.Pos(), "нужен прямой вызов функции")
			}
		case *ast.CallExpr:
			if IsLen(n, info.Uses) {
				if len(n.Args) != 1 {
					issue = reject(n.Pos(), "нужен один срез")
					return false
				}
				if _, ok := info.TypeOf(n.Args[0]).Underlying().(*types.Slice); !ok {
					issue = reject(n.Pos(), "len поддерживается только для среза")
					return false
				}
				if !owned(n.Args[0]) {
					ast.Inspect(n.Args[0], visit)
				}
				return false
			}
			id, _ := ast.Unparen(n.Fun).(*ast.Ident)
			callee, _ := info.Uses[id].(*types.Func)
			if callee == nil || callee.Pkg() != info.Defs[fn.Name].Pkg() || n.Ellipsis.IsValid() {
				issue = reject(n.Pos(), "вызовы и преобразования не поддерживаются")
				return false
			}
			sig := callee.Type().(*types.Signature)
			if sig.Recv() != nil || sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() == 0 || sig.Results().At(0).Name() == "" {
				issue = reject(n.Pos(), "вызовы и преобразования не поддерживаются")
				return false
			}
			if callee == info.Defs[fn.Name] {
				issue = reject(n.Pos(), "рекурсивный вызов "+id.Name)
				return false
			}
			l.Calls = append(l.Calls, n)
			for _, arg := range n.Args {
				ast.Inspect(arg, visit)
			}
			return false
		case *ast.ForStmt, *ast.RangeStmt:
			stmt := n.(ast.Stmt)
			fill, ok := checkFill(stmt, info)
			if !ok || !owned(fill.Target.X) {
				issue = reject(n.Pos(), "циклы не поддерживаются")
				return false
			}
			declare(fill.Counter)
			for _, x := range []ast.Expr{fill.Bound, fill.Target.Index, fill.Value} {
				if x != nil {
					ast.Inspect(x, visit)
				}
			}
			if l.Fills == nil {
				l.Fills = make(map[ast.Stmt]Fill)
			}
			l.Fills[stmt] = fill
			return false
		case *ast.DeferStmt:
			issue = reject(n.Pos(), "defer не поддерживается")
		default:
			issue = reject(n.Pos(), fmt.Sprintf("неподдерживаемая конструкция %T", n))
		}
		return issue == nil
	}
	ast.Inspect(fn.Body, visit)
	return issue
}

func directField(fields *types.Struct, pkg *types.Package, field *types.Var) bool {
	obj, idx, indirect := types.LookupFieldOrMethod(fields, false, pkg, field.Name())
	return !indirect && len(idx) == 1 && obj == field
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
