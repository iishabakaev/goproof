package subset

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

func checkSource(t *testing.T, src any) *Unknown {
	t.Helper()
	fs := token.NewFileSet()
	filename := "input.go"
	if src == nil {
		filename = "../../examples/allocate/allocate.go"
	}
	f, err := parser.ParseFile(fs, filename, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
		Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
	}
	if _, err := new(types.Config).Check("p", fs, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}
	return Check(f.Decls[len(f.Decls)-1].(*ast.FuncDecl), info, fs)
}

func TestSupported(t *testing.T) {
	if u := checkSource(t, nil); u != nil {
		t.Fatal(u)
	}
	for _, src := range []string{
		"func F()(r bool){return true || false}",
		"func F(p *int,s []int)(r int){if nil==p || s==nil{return}; return *p+s[len(s)-1]}",
		"type Q struct{P *int}; type S struct{V *Q; A []Q1};type Q1 struct{X int};func F(x S)(r S){r.V=x.V;_ = *x.V.P+x.A[0].X; return x}",
		"type S struct{V *int};func F(p *S)(r S){return (*p)}",
		"type S struct{V []int};func F(x S)(r int){return len(x.V)}",
		"type P struct{ X struct{ N *int } }; func F(p P)(r int){return *p.X.N}",
		"func F()(r,s int){return 0,1}",
		"func F(x int)(r int){var y int; return y}",
		"func F(x int)(r int){{x := 0; return x}}",
		"func F(x int)(r int){return r}",
		"func F(x int)(r int){x = 0; return x}",
		"func F(x int)(r int){return}",
		"func F(x int)(r int){if y:=x; y>0{return y}; return x}",
		"type S struct{}; func F(p S)(r S){return p}",
		"type S struct { X int }; func F()(r int){return S{1}.X}",
		"type int bool; func F(x int)(r int){return !x}",
		"const true = false; func F()(r bool){return true}",
		"type A string; const x A = \"abc\"; func F(a A)(r bool){return a != x}",
		"type P struct{ Meta struct{ Flag bool } }; func F(p P)(r bool){return p.Meta.Flag}",
		"type N int; type Q struct { n N }; type P struct { X Q }; func F(p P)(r N){return (p.X).n + 1}",
		"func F(true int, false bool)(r int){if false {return true}; return 0}",
		"func F(int, bool int)(r int){return int-bool}",
		"func F(x,y (int), b bool)(r int){ if !(x<y || x>=0) && b==true { {return -x+y} } else if x>0 {if x<=y {return x-y}} else {return 1}; return 12 }",
		"func F(x,y int)(r bool){return (x!=y) == (x==0)}",
		"func F(x int)(r int){return x + (-2147483648)}",
	} {
		if u := checkSource(t, "package p\n"+src); u != nil {
			t.Errorf("%s: %+v", src, u)
		}
	}
}

func TestUnknown(t *testing.T) {
	const head = "package p\n//line virtual.go:300\n"
	const fn = "func F(x int)(r int){"
	for name, marked := range map[string]string{
		"method":           "type T int; func @(T) F()(r int){return 0}",
		"generic":          "func F@[T any]()(r int){return 0}",
		"variadic":         "func F(x @...int)(r int){return 0}",
		"body":             "func @F()(r int)",
		"unnamed input":    "func F(@int)(r int){return 0}",
		"unnamed result":   "func F() @int{return 0}",
		"blank input":      "func F(x,@_ int)(r int){return x}",
		"blank result":     "func F()(@_ int){return 0}",
		"no result":        "func @F(){}",
		"results":          "func F()(r int,s @uint){return 0,1}",
		"uint":             "func F(x @uint)(r int){return 0}",
		"uint result":      "func F()(r @uint){return 0}",
		"shadow int":       "type int uint; func F(x @int)(r bool){return false}",
		"shadow bool":      "type bool = int; func F()(r @bool){return 0}",
		"alias":            "type I = int; func F()(r @I){return 0}",
		"pointer":          "func F(x @*map[int]int)(r int){return 0}",
		"declaration":      fn + "@type T int; return x}",
		"shadow":           fn + "{x := @int(0); return x}}",
		"read result":      fn + "return r @* 1}",
		"write":            fn + "x @+= 0; return x}",
		"increment":        fn + "@x++; return x}",
		"global":           "var y int; " + fn + "return @y}",
		"shadow true":      "var true = false; func F()(r bool){return @true}",
		"shadow false":     "var false bool; func F()(r bool){return @false}",
		"bare":             fn + "if false {_ = @F(x)}; return}",
		"init":             fn + "if y:=@F(x); y>0{return y}; return x}",
		"division":         fn + "return x@/2}",
		"constant product": fn + "return 1@*2}",
		"unary":            fn + "return @+x}",
		"loop":             fn + "@for {}}",
		"range":            fn + "@for range x{}; return x}",
		"defer":            fn + "@defer F(x); return x}",
		"call":             fn + "return @F(x)}",
		"panic":            fn + "@panic(x)}",
		"dead":             fn + "if false {return @F(x)}; return x}",
		"after return":     fn + "return x; return @F(x)}",
		"conversion":       fn + "return @int(x)}",
		"hex":              fn + "return @0xff}",
		"separator":        fn + "return @1_0}",
		"leading zero":     fn + "return @01}",
		"float":            fn + "return @1.0}",
		"byte column":      fn + "/*ё*/ return x @/ 2}",

		"scalar alias in field": "type S = string; type P struct { X S }; func F(p @P)(r string){return p.X}",
		"generic field":         "type S[T any] struct{ V T }; type P struct { X S[int] }; func F(p @P)(r int){return p.X.V}",
		"generic scalar":        "type S[T any] int; func F(p @S[int])(r int){return 1}",
		"embedding":             "type X struct { V bool }; type S struct { X }; func F(p @S)(r bool){return p.V}",
		"struct result":         "type S struct{ X *uint }; func F()(r @S){return}",
		"through pointer":       "type T struct{N int};func F(p *T)(r int){if false{@p.N=1};return}",
		"through index":         "type T struct{N int};func F(p []T)(r int){@p[0].N=1;return}",
		"indirect write":        "func F(p *int)(r int){@*p=0;return}",
		"element write":         "func F(p []int)(r int){@p[0]=0;return}",
		"cycle":                 "type S struct{N *S};func F(p @S)(r int){return}",
		"address":               "func F(a,b *int)(r bool){return a @== b}",
		"address in record":     "type T struct{P *int};func F(a,b T)(r bool){return a @!= b}",
		"string length":         "func F(s string)(r int){return @len(s)}",
		"struct equality":       "type S struct { X int }; func F(x,y S)(r bool){return x @== y}",
		"pointer field":         "type S struct { V *uint }; func F(x @S)(r int){return 1}",
		"slice field":           "type S struct { V []uint }; func F(x @S)(r int){return 1}",
		"anonymous":             "func F(s @struct{X int})(r int){return s.X}",
		"nested pointer":        "type P struct{ X struct{ N *map[string]int } }; func F(p @P)(r int){return 1}",
		"string plus":           "func F(s string)(r string){return s @+ s}",
		"string order":          "func F(s string)(r bool){return s @< \"abc\"}",
		"folded concat":         "func F()(r bool){return \"ab\" == \"a\" @+ \"b\"}",
		"folded order":          fn + "if false && (\"a\" @<= \"b\") { return 1 }; return 0}",
		"string index":          "func F(s string)(r bool){return @s[0] == 0}",
		"composite literal":     "type S struct { X,Y int }; func F()(r int){return S{1,2@*3}.X}",
		"mutable external":      "type S struct { X int }; var v S; func F()(r int){return @v.X}",
		"global write":          "var v int; " + fn + "@v = x;return}",
		"global field write":    "type S struct{X int};var v S; " + fn + "@v.X=x;return}",
		"dead blank":            "var v int; " + fn + "if false{_,_=x,@v};return}",
		"blank var":             fn + "var _ = x@*x;return}",
		"discarded call":        fn + "_,x=@F(x),1;return x}",
		"local const":           fn + "@const v=1;return v}",
		"unpacked call":         "func pair()(int,int){return 1,2}; " + fn + "a,b:=@pair();return a+b}",
		"dead literal":          "type S struct{X int}; " + fn + "if false{_ = S{X:x@/2}};return}",
		"unsupported constant":  "const x uint=3; func F()(r bool){return @x==x}",
	} {
		t.Run(name, func(t *testing.T) {
			before, after, ok := strings.Cut(marked, "@")
			if !ok {
				t.Fatal("missing position marker")
			}
			u := checkSource(t, head+before+after)
			want := token.Position{Filename: "input.go", Offset: len(head + before), Line: 3, Column: len(before) + 1}
			if u == nil || u.Position != want || u.Reason == "" {
				t.Fatalf("got %+v, want Unknown at %v", u, want)
			}
		})
	}
}

func TestLayoutLimits(t *testing.T) {
	for _, tc := range []struct {
		fields    string
		depth     int
		supported bool
	}{{"A,B", 8, true}, {"A,B", 16, false}, {"Next", maxDepth, true}, {"Next", maxDepth + 1, false}} {
		var src strings.Builder
		src.WriteString("package p\ntype T0 struct{}\n")
		for i := 1; i <= tc.depth; i++ {
			fmt.Fprintf(&src, "type T%d struct { %s T%d }\n", i, tc.fields, i-1)
		}
		fmt.Fprintf(&src, "func F(p T%d)(r bool){return true}", tc.depth)
		u := checkSource(t, src.String())
		if tc.supported != (u == nil) || u != nil && (!strings.Contains(u.Reason, "лимит") || u.Position.Line != tc.depth+3) {
			t.Errorf("%+v: %+v", tc, u)
		}
	}
}

func TestLayoutPathBudget(t *testing.T) {
	for _, size := range []int{32, 2048} {
		// Keep the node count and nesting depth below both other limits.
		src := "package p\ntype T0 struct{N int}\n"
		for i := range 10 {
			src += fmt.Sprintf("type T%d struct{A,B T%d}\n", i+1, i)
		}
		src += "type P struct{" + strings.Repeat("X", size) + " T10}\nfunc F(p P)(r bool){return true}"
		u := checkSource(t, src)
		if (u == nil) != (size == 32) || u != nil && !strings.Contains(u.Reason, "лимит") {
			t.Fatal(size, u)
		}
	}
}

func TestResultAndBodyLimits(t *testing.T) {
	for _, body := range []string{
		"func F()(r T%d){return}",
		"func F()(r bool){var x T%d;_ = x;return}",
		"func F()(r bool){if false{_ = T%d{}};return}",
	} {
		for _, depth := range []int{8, 16} {
			src := "package p\ntype T0 struct{}\n"
			for i := 1; i <= depth; i++ {
				src += fmt.Sprintf("type T%d struct{A,B T%d}\n", i, i-1)
			}
			u := checkSource(t, src+fmt.Sprintf(body, depth))
			if (u == nil) != (depth == 8) || u != nil && (!strings.Contains(u.Reason, "лимит") || u.Position.Line != depth+3) {
				t.Errorf("%s depth %d: %+v", body, depth, u)
			}
		}
	}
}
