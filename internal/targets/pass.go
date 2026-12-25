package targets

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/loader"
)

// FromPass collects targets from the current package, retaining the driver's
// typed trees. Only the int width is known about the build.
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
		for _, decl := range tree.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && !typedFunction(pass, fn) {
				return Report{}, fmt.Errorf("%s: incomplete type information for %s", name, fn.Name)
			}
		}
		p.Selected = append(p.Selected, name)
		p.Files = append(p.Files, loader.File{Name: name, Source: src, AST: tree})
	}
	return Collect(loader.Result{
		Build:    loader.Build{IntBits: int(size * 8)},
		Packages: []loader.Package{p},
	}), nil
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
	if fn.Doc == nil {
		return true
	}
	for _, fields := range []*ast.FieldList{fn.Type.Params, fn.Type.Results} {
		if fields == nil {
			continue
		}
		for _, field := range fields.List {
			if id, ok := ast.Unparen(field.Type).(*ast.Ident); ok && info.Uses[id] == nil {
				return false
			}
			for _, name := range field.Names {
				if info.Defs[name] == nil {
					return false
				}
			}
		}
	}
	if fn.Body == nil {
		return true
	}
	ok := true
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BlockStmt, *ast.IfStmt, *ast.ReturnStmt:
			return ok
		case *ast.Ident:
			ok = ok && info.Uses[x] != nil && info.Types[x].Type != nil
		case *ast.BasicLit, *ast.ParenExpr, *ast.UnaryExpr, *ast.BinaryExpr:
			ok = ok && info.Types[n.(ast.Expr)].Type != nil
		default:
			return false
		}
		return ok
	})
	return ok
}
