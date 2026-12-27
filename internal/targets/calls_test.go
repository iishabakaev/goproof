package targets

import (
	"go/ast"
	"go/types"
	"slices"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/loader"
)

func TestCallBindings(t *testing.T) {
	files := map[string]string{
		"a.go": `package p
//proof:ensures r == x
func F(x int)(r int){ return (first)((pair(x+1-1))) }
`,
		"z.go": `package p
//proof:ensures true
func pair(x int)(a int,b bool){return x,x>0}
//proof:ensures true
func first(x int,b bool)(r int){return x}
`,
	}
	pass := virtualPass(t, "386", files)
	for range 2 {
		report, err := FromPass(pass)
		if err != nil || len(report.Functions) != 3 {
			t.Fatal(report, err)
		}
		for _, f := range report.Functions {
			if f.Status != Ready || f.DependentContract() {
				t.Fatal(f)
			}
			if f.Decl.Name.Name != "F" {
				if f.ProofKey() == "" {
					t.Fatal("lost safe proof key")
				}
				continue
			}
			if len(f.Calls()) != 2 || f.ProofKey() != "" {
				t.Fatal(f)
			}
			for _, x := range f.Calls() {
				g := f.Callee(x)
				if g == nil || g.Package != f.Package || pass.TypesInfo.Defs[g.Decl.Name] != pass.TypesInfo.Uses[ast.Unparen(x.Fun).(*ast.Ident)] {
					t.Fatal(g)
				}
			}
		}
		slices.Reverse(pass.Files)
	}

	info := pass.TypesInfo
	fn := pass.Files[0].Decls[0].(*ast.FuncDecl)
	for n := range ast.Preorder(fn.Body) {
		bad := func() {
			t.Helper()
			if r, err := FromPass(pass); err == nil || len(r.Functions) != 0 {
				t.Errorf("accepted missing binding for %T at %v", n, pass.Fset.Position(n.Pos()))
			}
		}
		if id, ok := n.(*ast.Ident); ok {
			obj := info.Uses[id]
			delete(info.Uses, id)
			bad()
			info.Uses[id] = obj
		}
		if x, ok := n.(ast.Expr); ok {
			tv := info.Types[x]
			delete(info.Types, x)
			bad()
			if call, ok := x.(*ast.CallExpr); ok {
				corrupt := tv
				corrupt.Type = types.Typ[types.Bool]
				info.Types[call] = corrupt
				bad()
				arg := call.Args[0]
				info.Types[call] = tv
				argType := info.Types[arg]
				info.Types[arg] = corrupt
				bad()
				info.Types[arg] = argType
			}
			info.Types[x] = tv
		}
	}
	// The package still knows the declaration, but the driver omitted it.
	pass.Files = pass.Files[:1]
	r, err := FromPass(pass)
	if err != nil || len(r.Functions) != 1 || r.Functions[0].Status != Unknown || !strings.Contains(r.Functions[0].Diagnostics[0].Message, "selected files") {
		t.Fatal(r, err)
	}
}

func TestOpaqueCalls(t *testing.T) {
	cfg := fixture(t, map[string]string{
		"dep/dep.go": `package dep
const Key = 1
//proof:ensures r == x
func Id(x int)(r int){return x}
`,
		"a.go": `package p
import d "example.org/dep"
var mutable int
var indirect = pure
type N int
func (n N) id()(r int){return 1}
func skipped(x int)(r int){return x}
func generic[T any](x T)(r T){return x}
func variadic(x ...int)(r int){return 1}
//proof:ensures r == x
func pure(x int)(r int){return x}
//proof:ensures true
func foreign()(r int){if false{return d.Id(1)};return 0}
//proof:ensures true
func method(x N)(r int){return x.id()}
//proof:ensures true
func shadow()(r int){pure:=indirect;return pure(1)}
//proof:ensures true
func variable()(r int){return indirect(1)}
//proof:ensures true
func closure()(r int){return func()int{return 1}()}
//proof:ensures true
func typearg()(r int){return generic[int](1)}
//proof:ensures true
func inferred()(r int){return generic(1)}
//proof:ensures true
func many()(r int){return variadic(1)}
//proof:ensures true
func dead()(r int){return 0;return skipped(1)}
//proof:ensures true
func read()(r int){return pure(mutable)}
//proof:ensures true
func write()(r int){mutable = 1;return 1}
//proof:ensures true
func effect()(r int){if false {write()}; return 1}
//proof:ensures true
func unsupported()(r int){return pure(2*3)}
//proof:ensures true
func indirectRead()(r int){return read()}
//proof:ensures true
func recursive()(r int){if false {return recursive()};return 1}
//proof:ensures true
func skip()(r int){_ = skipped(1);return 1}
//proof:ensures true
func constant()(r int){return pure(d.Key)}
//proof:ensures pure(1) == 1
func directive()(r int){return 1}
`,
		"b.go": `package p
import . "example.org/dep"
//proof:ensures true
func dot()(r int){return Id(Key)}
`,
	})
	r := Collect(loader.Load(t.Context(), cfg, "."))
	if r.Incomplete() || len(r.Functions) != 24 {
		t.Fatal(r)
	}
	for _, f := range r.Functions {
		want := Unknown
		switch f.Decl.Name.Name {
		case "pure", "constant":
			want = Ready
		case "id", "skipped", "generic", "variadic":
			want = Skipped
		case "directive":
			want = Invalid
		}
		if f.Status != want || (want == Unknown && (len(f.Diagnostics) != 1 || !f.Diagnostics[0].Position.IsValid())) {
			t.Errorf("%s: got %s %v, want %s", f.Decl.Name, f.Status, f.Diagnostics, want)
		}
	}
}
