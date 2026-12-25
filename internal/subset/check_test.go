package subset

import (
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
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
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
		"results":          "func @F()(r,s int){return 0,1}",
		"uint":             "func F(x @uint)(r int){return 0}",
		"uint result":      "func F()(r @uint){return 0}",
		"shadow int":       "type int bool; func F(x @int)(r bool){return false}",
		"shadow bool":      "type bool = int; func F()(r @bool){return 0}",
		"alias":            "type I = int; func F()(r @I){return 0}",
		"pointer":          "func F(x @*int)(r int){return 0}",
		"declaration":      fn + "@var y int; return y}",
		"shadow":           fn + "{x @:= 0; return x}}",
		"read result":      fn + "return @r}",
		"write":            fn + "x @= 0; return x}",
		"increment":        fn + "@x++; return x}",
		"global":           "var y int; " + fn + "return @y}",
		"shadow true":      "const true = false; func F()(r bool){return @true}",
		"shadow false":     "var false bool; func F()(r bool){return @false}",
		"bare":             fn + "@return}",
		"init":             fn + "if @y:=x; y>0{return y}; return x}",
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
