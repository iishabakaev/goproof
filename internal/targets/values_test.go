package targets

import (
	"go/ast"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/loader"
)

func TestFileAndSignatureBindings(t *testing.T) {
	const ordinary = `package p
import "example.org/path"
const limit = 3
//proof:ensures r == (v.Id == records.First && limit == 3)
func Ordinary(v records.Row)(r bool){return v.Id==records.First}
//proof:ensures r == (v.Id == rec.First)
func OtherFile(v records.Row)(r bool){return false}
`
	const alias = `package p
import rec "example.org/path"
type Local struct { key rec.Key }
type Other string
const wrong Other = "first"
//proof:ensures r == (v.key == rec.First && max == limit)
func Alias(v Local,max int)(r bool){return v.key==rec.First && max==limit}
//proof:ensures r == rec.First
func Shadow(rec rec.Row)(r bool){return rec.First}
//proof:ensures r == (v.Id == records.First)
func OriginalName(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == path.First)
func LastSegment(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == rec.other)
func Private(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == rec.Missing)
func Missing(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == rec.Mutable)
func Variable(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == wrong)
func Mismatch(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id == u)
func Builtin(v rec.Row,u string)(r bool){return true}
//proof:ensures r == (v.Id == 1)
func Numeric(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id < "first")
func Order(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id + "!" == "first!")
func Concat(v rec.Row)(r bool){return true}
//proof:ensures r == (v == v)
func Whole(v rec.Row)(r bool){return true}
//proof:ensures r == (v.Id.Name == "first")
func Scalar(v rec.Row)(r bool){return true}
//proof:ensures r == (iota == 0)
func Iota()(r bool){return true}
//proof:requires limit > 0
//proof:ensures limit > 0
func Result()(limit int){return 1}
//proof:ensures r == (limit == 0)
func Param(limit int)(r bool){return limit==0}
//proof:ensures r
func Body()(r bool){return rec.Mutable == rec.First}
`
	const prefix = "package p\r\nimport d \"example.org/path\"\r\n//line virtual.go:90\r\n"
	const condition = "\t//proof:ensures r == (вход."
	cfg := fixture(t, map[string]string{
		"path/p.go": `package records
type Key string
const First Key = "first"
const other Key = "other"
var Mutable Key
type Row struct { Id Key; First, hidden bool }
`,
		"a.go": ordinary,
		"b.go": alias,
		"c.go": prefix + condition + "hidden)\r\nfunc Hidden(вход d.Row)(r bool){return false}\r\n" +
			condition + "Absent)\r\nfunc Absent(вход d.Row)(r bool){return false}\r\n",
	})
	r := Collect(loader.Load(t.Context(), cfg, "."))
	if r.Incomplete() || len(r.Packages) != 1 || len(r.Functions) != 22 {
		t.Fatalf("%+v", r)
	}
	for _, f := range r.Functions {
		name := f.Decl.Name.Name
		want := Invalid
		switch name {
		case "Ordinary", "Alias", "Shadow", "Param":
			want = Ready
		case "Body":
			want = Unknown
		}
		if f.Status != want {
			t.Errorf("%s: got %s, want %s: %v", name, f.Status, want, f.Diagnostics)
			continue
		}
		switch name {
		case "Hidden", "Absent":
			pos := f.Diagnostics[0].Position
			if !strings.HasSuffix(pos.Filename, "c.go") || pos.Column != len(condition)+1 || pos.Line != map[string]int{"Hidden": 4, "Absent": 6}[name] {
				t.Error(pos)
			}
		case "Shadow":
			sel := f.Goals[0].Checked.Expr.(*ast.BinaryExpr).Y.(*ast.SelectorExpr)
			uses := f.Goals[0].Checked.Uses
			if uses[sel.X.(*ast.Ident)] != f.Signature.Params().At(0) || !uses[sel.Sel].(*types.Var).IsField() {
				t.Fatal(uses)
			}
		case "Ordinary", "Alias":
			if !f.DependentContract() || f.ProofKey() != "" {
				t.Fatal(f)
			}
		case "Param":
			if f.DependentContract() || f.ProofKey() == "" {
				t.Fatal(f)
			}
		}
	}
}

func TestProofKeyDependencies(t *testing.T) {
	for _, s := range []string{
		"type T struct{A,B int}\n//proof:ensures r==1\nfunc F()(r int){p:=T{1,2};return p.A}",
		"type T int\n//proof:ensures r==1\nfunc F()(r int){var _ T;return 1}",
		"const x=1\n//proof:ensures r==1\nfunc F()(r int){y:=x;return y}",
		"const true=false\n//proof:ensures r==true\nfunc F()(r bool){return !false}",
		"const false=true\n//proof:requires false\n//proof:ensures r\nfunc F()(r bool){return true}",
		"const flag=true\n//proof:ensures r\nfunc F()(r bool){return flag}",
		"type int bool\n//proof:ensures r==x\nfunc F(x int)(r int){return x}",
		"type V struct {X string}\n//proof:ensures r==x.X\nfunc F(x V)(r string){return x.X}",
	} {
		r, err := FromPass(virtualPass(t, "amd64", map[string]string{"p.go": "package p\n" + s}))
		if err != nil || len(r.Functions) != 1 || r.Functions[0].Status != Ready || r.Functions[0].ProofKey() != "" {
			t.Errorf("%s: %+v %v", s, r, err)
		}
	}
}

func TestIncompleteSelectionInfo(t *testing.T) {
	const src = `package p
import m "math"
//proof:ensures r == (p.N == m.MaxInt32)
func F(p P)(r bool){return p.N==m.MaxInt32}
type P struct { N int }
`
	removeUse := func(name string) func(*analysis.Pass) {
		return func(p *analysis.Pass) {
			for id := range p.TypesInfo.Uses {
				if id.Name == name {
					delete(p.TypesInfo.Uses, id)
				}
			}
		}
	}
	for name, change := range map[string]func(*analysis.Pass){
		"scope":     func(p *analysis.Pass) { clear(p.TypesInfo.Scopes) },
		"selection": func(p *analysis.Pass) { clear(p.TypesInfo.Selections) },
		"package":   removeUse("m"),
		"field":     removeUse("N"),
		"constant":  removeUse("MaxInt32"),
		"expression": func(p *analysis.Pass) {
			for x := range p.TypesInfo.Types {
				if _, ok := x.(*ast.SelectorExpr); ok {
					delete(p.TypesInfo.Types, x)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			pass := virtualPass(t, "amd64", map[string]string{"p.go": src})
			if r, err := FromPass(pass); err != nil || len(r.Functions) != 1 || r.Functions[0].Status != Ready {
				t.Fatal(r, err)
			}
			change(pass)
			if r, err := FromPass(pass); err == nil || len(r.Functions) != 0 {
				t.Fatal(r, err)
			}
		})
	}
}

func TestIncompleteConstantFold(t *testing.T) {
	// At 32 bits the untyped sum would wrap if mistaken for a runtime
	// expression. Losing the fold must not prove the opposite comparison.
	const src = `package p
//proof:ensures !r
func F()(r bool){return (2147483647+1) > 0}
`
	pass := virtualPass(t, "386", map[string]string{"p.go": src})
	if r, err := FromPass(pass); err != nil || r.Functions[0].Status != Ready {
		t.Fatal(r, err)
	}
	for expr, tv := range pass.TypesInfo.Types {
		switch expr.(type) {
		case *ast.BinaryExpr, *ast.UnaryExpr, *ast.ParenExpr:
			tv.Value = nil
			pass.TypesInfo.Types[expr] = tv
		}
	}
	if r, err := FromPass(pass); err == nil || len(r.Functions) != 0 {
		t.Fatal("accepted incomplete constant expression")
	}
}

func TestStateBindings(t *testing.T) {
	const src = `package p
type V struct{X int}
const ok = true
//proof:ensures ok && r.X == x
func F(x int)(r V, ok bool){
 var v V
 x,old,_:=1,x,0
 if y:=old; y>0 {v.X=y}
 r,ok=V{X:v.X}, (2147483647+1)>0
 _ = x
 return
}
`
	pass := virtualPass(t, "386", map[string]string{"p.go": src})
	r, err := FromPass(pass)
	if err != nil || r.Functions[0].Status != Ready {
		t.Fatal(r, err)
	}
	f := r.Functions[0]
	if len(f.Outputs) != 2 || f.Outputs[0].Place.Root != f.Signature.Results().At(0) || f.Outputs[0].Place.Path != ".X" || f.Outputs[1].Place.Root != f.Signature.Results().At(1) || f.DependentContract() {
		t.Fatal(f)
	}
	// Removing any one binding on this supported body must fail closed.
	for n := range ast.Preorder(f.Decl.Body) {
		info := pass.TypesInfo
		bad := func() {
			t.Helper()
			if r, err := FromPass(pass); err == nil || len(r.Functions) != 0 {
				t.Errorf("accepted missing binding for %T at %v", n, pass.Fset.Position(n.Pos()))
			}
		}
		switch x := n.(type) {
		case *ast.Ident:
			for _, m := range []map[*ast.Ident]types.Object{info.Uses, info.Defs} {
				if v := m[x]; v != nil {
					delete(m, x)
					bad()
					m[x] = v
				}
			}
		case *ast.SelectorExpr:
			v := info.Selections[x]
			delete(info.Selections, x)
			bad()
			info.Selections[x] = v
		}
		if x, ok := n.(ast.Expr); ok {
			if tv, ok := info.Types[x]; ok {
				delete(info.Types, x)
				bad()
				if tv.Value != nil {
					blank := tv
					blank.Value = nil
					info.Types[x] = blank
					bad()
				}
				info.Types[x] = tv
			}
		}
	}
}

func TestStateContractScope(t *testing.T) {
	for _, tc := range []struct{ directive, reason string }{
		{"requires ok", "unavailable in requires"},
		{"ensures local", "unknown name"},
		{"ensures out.Missing == 0", "unknown or inaccessible field"},
	} {
		s := "package p\nconst ok=true\ntype V struct{X int}\n//proof:" + tc.directive + "\n//proof:ensures ok\nfunc F()(out V, ok bool){local:=true;return V{},local}"
		got, err := FromPass(virtualPass(t, "amd64", map[string]string{"p.go": s}))
		if err != nil || len(got.Functions) != 1 {
			t.Fatal(got, err)
		}
		f := got.Functions[0]
		if f.Status != Invalid || len(f.Diagnostics) != 1 || f.Diagnostics[0].Position.Line != 4 || !strings.Contains(f.Diagnostics[0].Message, tc.reason) {
			t.Fatal(f)
		}
	}
}

func TestReadBindings(t *testing.T) {
	const body = `package p
type V struct{Items []int; P *int}
//proof:safe
//proof:ensures r==(v!=nil && v.P!=nil && len(v.Items)>0 && *v.P==v.Items[0])
func F(v *V)(r bool){return v!=nil && v.P!=nil && len(v.Items)>0 && *v.P==v.Items[0]}
`
	pass := virtualPass(t, "amd64", map[string]string{"p.go": body})
	r, err := FromPass(pass)
	if err != nil || len(r.Functions) != 1 {
		t.Fatal(err, r)
	}
	f := r.Functions[0]
	if f.Status != Ready || len(f.Calls()) != 0 || len(f.Goals) != 2 || f.ProofKey() != "" {
		t.Fatal(f)
	}
	for node := range ast.Preorder(f.Decl.Body) {
		bad := func() {
			t.Helper()
			if _, err := FromPass(pass); err == nil {
				t.Errorf("accepted missing binding for %T at %v", node, pass.Fset.Position(node.Pos()))
			}
		}
		if id, ok := node.(*ast.Ident); ok {
			if v := pass.TypesInfo.Uses[id]; v != nil {
				delete(pass.TypesInfo.Uses, id)
				bad()
				pass.TypesInfo.Uses[id] = v
			}
		}
		if x, ok := node.(ast.Expr); ok {
			if v, ok := pass.TypesInfo.Types[x]; ok {
				delete(pass.TypesInfo.Types, x)
				bad()
				pass.TypesInfo.Types[x] = v
			}
		}
	}
	for _, tc := range []struct {
		src    string
		status Status
	}{
		{"//proof:ensures len(s)>0\nfunc F(s []int,len int)(r int){return len}", Invalid},
		{"//proof:ensures p!=nil\nfunc F(p *int,nil int)(r int){return nil}", Invalid},
		{"//proof:ensures r==nil+len\nfunc F(len,nil int)(r int){return len+nil}", Ready},
		{"const nil = 7\n//proof:ensures r==nil\nfunc F()(r int){return nil}", Ready},
		{"type Q struct{N int}\n//proof:ensures r==p.n\nfunc F(p *Q)(r int){return p.N}", Invalid},
		{"type Q struct{N int}\n//proof:safe\nfunc F(p *Q)(r int){if false{p.N=1};return}", Unknown},
		{"//proof:safe\nfunc F(s []int)(r int){if false{_ = append(s,1)};return}", Unknown},
		{"//proof:safe\nfunc F(s []int)(r int){if false{_ = make([]int,1,2)};return}", Unknown},
		{"//proof:safe\nfunc F(s []int)(r int){if false{_ = s[:]};return}", Unknown},
		{"//proof:safe\nfunc F(p,q *int)(r bool){return p==q}", Unknown},
		{"//proof:safe\nfunc F(p *int)(r bool){return nil!=p}", Ready},
	} {
		pass := virtualPass(t, "amd64", map[string]string{"p.go": "package p\n" + tc.src})
		r, err := FromPass(pass)
		if err != nil || len(r.Functions) != 1 || r.Functions[0].Status != tc.status {
			t.Error(tc, err, r)
		}
	}
}

func TestReadInaccessibleField(t *testing.T) {
	const prefix = "package p\r\nimport d \"example.org/path\"\r\n//line fake.go:12\r\n"
	for _, expr := range []string{"вход.P.hidden", "вход.S[0].hidden", "(*вход.P).hidden"} {
		before := "//proof:ensures r==" + strings.TrimSuffix(expr, "hidden")
		cfg := fixture(t, map[string]string{
			"path/p.go": "package d\ntype Row struct{hidden int}",
			"p.go":      prefix + before + "hidden\r\nfunc F(вход Box)(r int){return}\r\ntype Box struct{P *d.Row; S []d.Row}",
		})
		r := Collect(loader.Load(t.Context(), cfg, "."))
		if r.Incomplete() || len(r.Functions) != 1 || r.Functions[0].Status != Invalid {
			t.Fatal(r)
		}
		d := r.Functions[0].Diagnostics[0]
		if d.Position.Line != 4 || d.Position.Column != len(before)+1 || !strings.Contains(d.Message, "inaccessible field") {
			t.Fatal(d)
		}
	}
}
