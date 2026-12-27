package targets

import (
	"go/ast"
	"strings"
	"testing"
)

func TestLocalSliceSubset(t *testing.T) {
	const prefix = "package p\ntype Box struct{ A []int }\n//line other.go:42\n//proof:safe\nfunc F(s []int, i int)(r int){ a:=make([]int,3); if false { "
	const suffix = " }; return len(a) }"
	for _, body := range []string{
		"s[0]=1", "a=s", "a=nil", "a=make([]int,2)", "a,s=s,a", "s,a=a,s",
		"a,b:=s,0;_=b; a[0]=i", "b:=a; a[0]=1; r=b[0]", "var b=a; b[1]=0",
		"b:=Box{a}; r=b.A[0]", "var b Box; b.A=a", "_=a[:]", "_=&a",
		"_=append(a,1)", "_=make([]int,1,2)", "_=make([]bool,1)", "_=make([]int,uint(3))",
		"for i=range a {a[i]=i}", "for i,v:=range a {a[i]=v}", "for i:=range s {a[i]=i}",
		"for i:=range a {s[i]=i}", "for i:=range a {a[i]=a[i]+1}", "for i:=range a {a[i]=s[i]}",
		"for i:=range a {a[0]=i}", "for i:=range a {a[i]=i;break}", "for i:=range a {i++;a[i]=0}",
		"for i:=range a {a=nil; a[i]=i}", "for i:=range a {a[i]=len(a)}",
		"for i=0;i<len(a);i++{a[i]=i}", "for i:=1;i<len(a);i++{a[i]=i}",
		"for j:=0;i<len(a);j++{a[j]=j}", "for j:=0;j<len(a);i++{a[j]=j}",
		"for j:=0;j<i;j++{i--;a[j]=j}", "for j:=0;j<j;j++{a[j]=0}",
		"for j:=0;j<=len(a);j++{a[j]=j}", "for j:=0;j<len(a);j--{a[j]=j}",
		"for j:=0;j<len(s);j++{a[j]=j}", "for j:=0;j<len(a);j++{a[i]=j}",
	} {
		t.Run(body, func(t *testing.T) {
			src := prefix + body + suffix
			r, err := FromPass(virtualPass(t, "amd64", map[string]string{"p.go": src}))
			if err != nil || len(r.Functions) != 1 || r.Functions[0].Status != Unknown || len(r.Functions[0].Diagnostics) != 1 {
				t.Fatal(r, err)
			}
			pos := r.Functions[0].Diagnostics[0].Position
			if pos.Filename != "p.go" || pos.Line != 5 || pos.Offset < len(prefix) || pos.Offset >= len(prefix)+len(body) {
				t.Fatal(pos)
			}
		})
	}
}

func TestLocalSliceBindings(t *testing.T) {
	const src = `package p
//proof:safe
func F(n int)(r int){
 a:=make([]int,n)
 for i:=range a {a[i]=i}
 for i:=0;i<len(a);i++ {a[i]=n-i-1}
 return a[0]
}
//proof:safe
func G()(r int){if false{return F(2)};return}
//proof:safe
func H()(s []int){a:=make([]int,2); return a}
//proof:safe
func J()(s Box){a:=make([]int,2); return Box{A:a}}
type Box struct{ A []int }
//proof:safe
func K()(r int){_=make([]int,2); return}
//proof:safe
func Reuse(s []int)(r int){a:=make([]int,1); a,b:=s,0; a[0]=b; return}
//proof:safe
func Pass()(r int){a:=make([]int,1); return Use(a)}
//proof:safe
func Use(s []int)(r int){return len(s)}
`
	pass := virtualPass(t, "386", map[string]string{"p.go": src})
	got, err := FromPass(pass)
	if err != nil || len(got.Functions) != 8 {
		t.Fatal(got, err)
	}
	for i, want := range []Status{Ready, Unknown, Unknown, Unknown, Ready, Unknown, Unknown, Ready} {
		if f := got.Functions[i]; f.Status != want || f.ProofKey() != "" {
			t.Fatal(f.Decl.Name, f.Status, f.Diagnostics)
		}
	}
	f := got.Functions[0]
	if len(f.Calls()) != 0 || len(f.Fills) != 2 || !strings.Contains(got.Functions[1].Diagnostics[0].Message, "allocating slices") {
		t.Fatal(got.Functions)
	}
	info := pass.TypesInfo
	for node := range ast.Preorder(f.Decl.Body) {
		bad := func() {
			t.Helper()
			if _, err := FromPass(pass); err == nil {
				t.Errorf("accepted missing binding for %T at %v", node, pass.Fset.Position(node.Pos()))
			}
		}
		if id, ok := node.(*ast.Ident); ok {
			if v := info.Uses[id]; v != nil {
				delete(info.Uses, id)
				bad()
				info.Uses[id] = v
			}
			if v := info.Defs[id]; v != nil {
				delete(info.Defs, id)
				bad()
				info.Defs[id] = v
			}
		}
		if x, ok := node.(ast.Expr); ok {
			if v, ok := info.Types[x]; ok {
				delete(info.Types, x)
				bad()
				info.Types[x] = v
			}
		}
	}
}

func TestLocalSliceShadowedBuiltins(t *testing.T) {
	for _, src := range []string{
		"//proof:ensures r==n\nfunc make(n int)(r int){return n}\n//proof:safe\nfunc F()(r int){return make(2)}",
		"//proof:ensures r==1\nfunc len(a []int)(r int){return 1}\n//proof:safe\nfunc F()(r int){a:=make([]int,3); for i:=0;i<len(a);i++{a[i]=i};return a[1]}",
	} {
		got, err := FromPass(virtualPass(t, "386", map[string]string{"p.go": "package p\n" + src}))
		if err != nil || len(got.Functions) != 2 {
			t.Fatal(got, err)
		}
		f := got.Functions[1]
		if strings.Contains(src, "func make") {
			if f.Status != Ready || len(f.Calls()) != 1 || f.Callee(f.Calls()[0]).Decl.Name.Name != "make" {
				t.Fatal(f)
			}
		} else if f.Status != Unknown {
			t.Fatal(f)
		}
	}
}
