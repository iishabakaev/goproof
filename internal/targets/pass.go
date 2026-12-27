package targets

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/subset"
)

// FromPass collects non-test targets from the driver's syntax trees.
// Only the int width is known about the build.
func FromPass(pass *analysis.Pass) (Report, error) {
	if pass == nil || pass.Pkg == nil || !pass.Pkg.Complete() || len(pass.TypeErrors) != 0 ||
		pass.Fset == nil || len(pass.Files) == 0 || pass.TypesInfo == nil ||
		pass.TypesInfo.Defs == nil || pass.TypesInfo.Uses == nil || pass.TypesInfo.Types == nil {
		return Report{}, fmt.Errorf("incomplete typed package in analysis pass")
	}
	sizes := reflect.ValueOf(pass.TypesSizes)
	if !sizes.IsValid() || sizes.Kind() == reflect.Pointer && sizes.IsNil() {
		return Report{}, fmt.Errorf("%s: missing type sizes", pass.Pkg.Path())
	}
	size := pass.TypesSizes.Sizeof(types.Typ[types.Int])
	if size != 4 && size != 8 {
		return Report{}, fmt.Errorf("%s: unexpected int size %d", pass.Pkg.Path(), size)
	}
	p := loader.Package{
		Path: pass.Pkg.Path(), FileSet: pass.Fset,
		TypesInfo: pass.TypesInfo, TypesSizes: pass.TypesSizes,
	}
	for _, tree := range pass.Files {
		if tree == nil {
			return Report{}, fmt.Errorf("%s: missing syntax tree", p.Path)
		}
		file := pass.Fset.File(tree.FileStart)
		if file == nil || tree.FileStart != file.Pos(0) || tree.FileEnd != file.End() {
			return Report{}, fmt.Errorf("%s: cannot match syntax tree to file set", p.Path)
		}
		name := file.Name()
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if name == "" || pass.ReadFile == nil {
			return Report{}, fmt.Errorf("%s: cannot read source %q", p.Path, name)
		}
		src, err := pass.ReadFile(name)
		if err != nil {
			return Report{}, fmt.Errorf("read %s: %w", name, err)
		}
		if !matchesSource(tree, file, src) {
			return Report{}, fmt.Errorf("%s: source does not match typed tree", name)
		}
		if tree.Name.Name != pass.Pkg.Name() {
			return Report{}, fmt.Errorf("%s: unexpected package %s", name, tree.Name.Name)
		}
		// A package-only fallback is safe only without visible imports.
		scope := pass.TypesInfo.Scopes[tree]
		if scope != nil && scope.Parent() != pass.Pkg.Scope() {
			return Report{}, fmt.Errorf("%s: wrong file scope", name)
		}
		for _, spec := range tree.Imports {
			if spec.Name != nil && spec.Name.Name == "_" {
				continue
			}
			if scope == nil {
				return Report{}, fmt.Errorf("%s: incomplete file scope", name)
			}
		}
		for _, decl := range tree.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && !typedFunction(pass, fn) {
				return Report{}, fmt.Errorf("%s: incomplete type information for %s", name, fn.Name)
			}
		}
		p.Selected = append(p.Selected, name)
		p.Files = append(p.Files, loader.File{Name: name, Source: src, AST: tree})
	}
	// A test declaration can shadow a builtin in a directive, a signature,
	// or even an initializer folded into another file's constants. A driver
	// may also have filtered the trees without filtering the package scope.
	mixed := len(p.Files) != len(pass.Files)
	if scope := pass.Pkg.Scope(); scope.NumChildren() > len(pass.Files) {
		ordinary := 0
		for i := range scope.NumChildren() {
			file := pass.Fset.File(scope.Child(i).Pos())
			if file == nil {
				return Report{}, fmt.Errorf("%s: cannot match file scope to file set", p.Path)
			}
			if strings.HasSuffix(file.Name(), "_test.go") {
				mixed = true
			} else {
				ordinary++
			}
		}
		// In an ordinary package keep the original bindings even for
		// declarations outside the selection. link diagnoses omitted callees.
		if mixed && ordinary != len(p.Files) {
			return Report{}, fmt.Errorf("%s: incomplete non-test file selection", p.Path)
		}
	}
	if mixed && len(p.Files) > 0 {
		info, err := checkNonTest(pass, p.Files)
		if err != nil {
			return Report{}, fmt.Errorf("%s: cannot type-check non-test files: %w", p.Path, err)
		}
		p.TypesInfo = info
	}
	return Collect(loader.Result{
		Build:    loader.Build{IntBits: int(size * 8)},
		Packages: []loader.Package{p},
	}), nil
}

// Use the driver's resolution for each source import path, including
// vendored packages. Loading again from the host could change the build.
type passImports map[string]*types.Package

func (imports passImports) Import(path string) (*types.Package, error) {
	p := imports[path]
	if p == nil || !p.Complete() {
		return nil, fmt.Errorf("incomplete import %q", path)
	}
	return p, nil
}

func importBinding(info *types.Info, tree *ast.File, spec *ast.ImportSpec) *types.PkgName {
	if name := info.PkgNameOf(spec); name != nil || spec.Name != nil {
		return name
	}
	// Drivers may omit Info.Implicits. An unrenamed import still has
	// a binding at this position in the file scope checked by FromPass.
	scope := info.Scopes[tree]
	for _, id := range scope.Names() {
		if obj, ok := scope.Lookup(id).(*types.PkgName); ok && obj.Pos() == spec.Pos() {
			return obj
		}
	}
	return nil
}

func checkNonTest(pass *analysis.Pass, files []loader.File) (*types.Info, error) {
	imports := passImports{}
	var trees []*ast.File
	for _, file := range files {
		trees = append(trees, file.AST)
		for _, spec := range file.AST.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, err
			}
			name := importBinding(pass.TypesInfo, file.AST, spec)
			if name == nil || name.Pkg() != pass.Pkg || name.Pos() != spec.Pos() || name.Imported() == nil {
				return nil, fmt.Errorf("%s: missing import binding for %q", file.Name, path)
			}
			if other := imports[path]; other != nil && other != name.Imported() {
				return nil, fmt.Errorf("%s: inconsistent imports of %q", file.Name, path)
			}
			imports[path] = name.Imported()
		}
	}
	info := &types.Info{
		Defs: make(map[*ast.Ident]types.Object), Uses: make(map[*ast.Ident]types.Object),
		Types: make(map[ast.Expr]types.TypeAndValue), Scopes: make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}
	cfg := types.Config{Sizes: pass.TypesSizes, GoVersion: pass.Pkg.GoVersion(), Importer: imports}
	_, err := cfg.Check(pass.Pkg.Path(), pass.Fset, trees, info)
	return info, err
}

// A stale overlay can change a directive or an operator without moving any
// tokens. Parse for comparison only, preserving the original position base
// and object resolution mode without adding files to the driver's file set.
func matchesSource(tree *ast.File, file *token.File, src []byte) bool {
	if len(src) != file.Size() {
		return false
	}
	fs := token.NewFileSet()
	if file.Base() > fs.Base() {
		fs.AddFile("", file.Base()-1, 0)
	}
	mode := parser.ParseComments
	if tree.Scope == nil {
		mode |= parser.SkipObjectResolution
	}
	parsed, err := parser.ParseFile(fs, file.Name(), src, mode)
	return err == nil && slices.Equal(file.Lines(), fs.File(parsed.FileStart).Lines()) &&
		reflect.DeepEqual(tree, parsed)
}

// Collect requires a signature even for skipped functions. For contracts,
// check the bindings and expression types used by the supported Go subset.
func typedFunction(pass *analysis.Pass, fn *ast.FuncDecl) bool {
	info := pass.TypesInfo
	obj, _ := info.Defs[fn.Name].(*types.Func)
	if obj == nil || obj.Pkg() != pass.Pkg || obj.Pos() != fn.Name.Pos() || obj.Type() == nil {
		return false
	}
	sig, ok := obj.Type().(*types.Signature)
	if !ok || sig == nil {
		return false
	}
	if fn.Doc == nil {
		return true
	}
	for i, fields := range []*ast.FieldList{fn.Type.Params, fn.Type.Results} {
		tuple := []*types.Tuple{sig.Params(), sig.Results()}[i]
		if fields.NumFields() != tuple.Len() {
			return false
		}
		if fields == nil {
			continue
		}
		index := 0
		for _, field := range fields.List {
			typ := ast.Unparen(field.Type)
			for {
				if ptr, ok := typ.(*ast.StarExpr); ok {
					typ = ast.Unparen(ptr.X)
				} else if sl, ok := typ.(*ast.ArrayType); ok && sl.Len == nil {
					typ = ast.Unparen(sl.Elt)
				} else {
					break
				}
			}
			switch t := typ.(type) {
			case *ast.Ident:
				if info.Uses[t] == nil {
					return false
				}
			case *ast.SelectorExpr:
				if info.Uses[t.Sel] == nil {
					return false
				}
				if id, ok := t.X.(*ast.Ident); ok {
					pkg, ok := info.Uses[id].(*types.PkgName)
					if !ok || pkg.Imported() == nil {
						return false
					}
				}
			}
			if len(field.Names) == 0 {
				index++
			}
			for _, name := range field.Names {
				if info.Defs[name] != tuple.At(index) {
					return false
				}
				index++
			}
		}
	}
	if fn.Body == nil {
		return true
	}
	ok = true
	// Losing the value of a folded expression can turn an unbounded
	// intermediate into a wrapping operation in both encoders.
	typed := func(x ast.Expr, mustFold bool) bool {
		tv := info.Types[x]
		return tv.Type != nil && (!mustFold || tv.Value != nil)
	}
	constant := func(x ast.Expr) bool { return info.Types[x].Value != nil }
	declared := func(id *ast.Ident) bool {
		v, _ := info.Defs[id].(*types.Var)
		return v != nil && v.Pos() == id.Pos() && v.Pkg() == pass.Pkg && v.Type() != nil && v.Name() == id.Name && info.Uses[id] == nil
	}
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BlockStmt, *ast.IfStmt, *ast.ReturnStmt, *ast.DeclStmt, *ast.ExprStmt, *ast.ForStmt, *ast.IncDecStmt:
			return ok
		case *ast.RangeStmt:
			id, _ := x.Key.(*ast.Ident)
			if x.Tok == token.DEFINE && id != nil && x.Value == nil {
				ok = ok && declared(id)
				ast.Inspect(x.X, visit)
				ast.Inspect(x.Body, visit)
			}
			return false
		case *ast.CallExpr:
			id, _ := ast.Unparen(x.Fun).(*ast.Ident)
			if id == nil {
				return false // not a supported call
			}
			obj := info.Uses[id]
			ok = ok && obj != nil && obj.Name() == id.Name
			if obj == types.Universe.Lookup("make") {
				ok = ok && info.Types[id].IsBuiltin() && typed(x, false) && !constant(x) &&
					len(x.Args) >= 1 && info.Types[x.Args[0]].IsType() && types.Identical(info.TypeOf(x), info.TypeOf(x.Args[0]))
				return ok
			}
			if obj == types.Universe.Lookup("len") {
				ok = ok && info.Types[id].IsBuiltin() && len(x.Args) == 1 && typed(x, false) && typed(x.Args[0], false)
				if !ok {
					return false
				}
				if _, slice := info.TypeOf(x.Args[0]).Underlying().(*types.Slice); slice {
					ok = !constant(x) && types.Identical(info.TypeOf(x), types.Typ[types.Int])
					return ok
				}
				return false
			}
			f, direct := obj.(*types.Func)
			if !direct || f.Pkg() != pass.Pkg {
				return false
			}
			sig, _ := f.Type().(*types.Signature)
			if sig == nil {
				ok = false
				return false
			}
			if sig.TypeParams().Len() != 0 || sig.Variadic() || sig.Results().Len() == 0 {
				return false
			}
			var result types.Type = sig.Results()
			if sig.Results().Len() == 1 {
				result = sig.Results().At(0).Type()
			}
			ok = ok && pass.Pkg.Scope().Lookup(id.Name) == f && typed(x, false) && !constant(x) &&
				types.Identical(info.TypeOf(x), result) && types.Identical(info.TypeOf(x.Fun), sig) &&
				subset.FitsTuple(info, x.Args, sig.Params())
			return ok // also validate parentheses, the identifier and every argument
		case *ast.GenDecl:
			return ok && x.Tok == token.VAR
		case *ast.ValueSpec:
			for _, id := range x.Names {
				ok = ok && declared(id)
			}
			if x.Type != nil {
				ast.Inspect(x.Type, visit)
			}
			for _, value := range x.Values {
				ast.Inspect(value, visit)
			}
			return false
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				id, _ := ast.Unparen(lhs).(*ast.Ident)
				switch {
				case x.Tok == token.DEFINE && id != nil:
					// Neither new nor reused identifiers in := need a Types entry.
					v, _ := info.Uses[id].(*types.Var)
					ok = ok && (declared(id) || v != nil && info.Defs[id] == nil && id.Name == v.Name())
				case id != nil && id.Name == "_":
				default:
					ast.Inspect(lhs, visit)
				}
			}
			for _, rhs := range x.Rhs {
				ast.Inspect(rhs, visit)
			}
			return false
		case *ast.CompositeLit:
			ok = ok && typed(x, false)
			if !ok {
				return false
			}
			if _, record := info.TypeOf(x).Underlying().(*types.Struct); !record {
				return false
			}
			if x.Type != nil {
				ast.Inspect(x.Type, visit)
			}
			for _, elt := range x.Elts {
				if kv, keyed := elt.(*ast.KeyValueExpr); keyed {
					key, _ := kv.Key.(*ast.Ident)
					field, _ := info.Uses[key].(*types.Var)
					ok = ok && key != nil && field != nil && field.IsField() && field.Name() == key.Name
					elt = kv.Value
				}
				ast.Inspect(elt, visit)
			}
			return false
		case *ast.StarExpr:
			ok = ok && typed(x, false)
			if ok && !info.Types[x].IsType() {
				t := info.TypeOf(x.X)
				if t == nil {
					ok = false
					return false
				}
				if p, ptr := t.Underlying().(*types.Pointer); ptr {
					ok = ok && !constant(x) && types.Identical(info.TypeOf(x), p.Elem())
				}
			}
		case *ast.ArrayType:
			return ok && x.Len == nil
		case *ast.IndexExpr:
			t := info.TypeOf(x.X)
			if t == nil {
				ok = false
				return false
			}
			if s, slice := t.Underlying().(*types.Slice); slice {
				ok = ok && typed(x, false) && !constant(x) && types.Identical(info.TypeOf(x), s.Elem())
				return ok
			}
			return false
		case *ast.StructType:
			for _, field := range x.Fields.List {
				ast.Inspect(field.Type, visit)
			}
			return false
		case *ast.SelectorExpr:
			obj := info.Uses[x.Sel]
			_, isConst := obj.(*types.Const)
			ok = ok && obj != nil && typed(x, isConst)
			if id, isID := x.X.(*ast.Ident); isID {
				if pkg, isPkg := info.Uses[id].(*types.PkgName); isPkg {
					ok = ok && pkg.Imported() != nil && pkg.Imported().Scope().Lookup(x.Sel.Name) == obj
					return false
				}
			}
			sel := info.Selections[x]
			ok = ok && sel != nil && sel.Obj() == obj
			if ok {
				ast.Inspect(x.X, visit)
			}
			return false
		case *ast.Ident:
			_, isConst := info.Uses[x].(*types.Const)
			ok = ok && info.Uses[x] != nil && info.Uses[x].Name() == x.Name && typed(x, isConst)
			ok = ok && subset.IsNil(x, info.Uses) == info.Types[x].IsNil()
		case *ast.BasicLit:
			ok = ok && typed(x, true)
		case *ast.ParenExpr:
			ok = ok && typed(x, constant(x.X))
		case *ast.UnaryExpr:
			ok = ok && typed(x, constant(x.X))
		case *ast.BinaryExpr:
			ok = ok && typed(x, constant(x.X) && constant(x.Y))
		default:
			return false
		}
		return ok
	}
	ast.Inspect(fn.Body, visit)
	return ok
}
