package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

func signature(t *testing.T, decl string) *types.Signature {
	t.Helper()
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "f.go", "package p; var global bool; func f"+decl, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check("p", fs, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return pkg.Scope().Lookup("f").Type().(*types.Signature)
}

func TestCheck(t *testing.T) {
	sig := signature(t, "(x int, ok bool) (r int)")
	shadow := signature(t, "(true, false int) (r bool)")
	named := signature(t, "(x int) (true int)")
	for _, tc := range []struct {
		sig  *types.Signature
		d    Directive
		text string
	}{
		{sig, Requires, "(x + 1) - -x <= 18446744073709551616 && !ok"},
		{sig, Requires, "true != false || ok == true"},
		{sig, Ensures, "r == x + 1 || r != x"},
		{sig, Ensures, "x < r && x > 0 && r >= 1"},
		{shadow, Requires, "true > false"},
		{shadow, Ensures, "r == (true != false)"},
		{named, Ensures, "true == x"},
	} {
		t.Run(tc.text, func(t *testing.T) {
			start, fs := source(t, tc.text)
			expr, err := Parse(tc.text, start, fs)
			if err != nil {
				t.Fatal(err)
			}
			c, err := Check(expr, tc.d, tc.sig, fs)
			if err != nil {
				t.Fatal(err)
			}
			if c.Expr != expr || c.Directive != tc.d || expr.Pos() != start {
				t.Fatal("lost condition or position")
			}
			objects := map[string]types.Object{"true": types.Universe.Lookup("true"), "false": types.Universe.Lookup("false")}
			for v := range tc.sig.Params().Variables() {
				objects[v.Name()] = v
			}
			r := tc.sig.Results().At(0)
			objects[r.Name()] = r
			for node := range ast.Preorder(expr) {
				e := node.(ast.Expr)
				want := types.Bool
				switch n := e.(type) {
				case *ast.Ident:
					obj := objects[n.Name]
					if c.Uses[n] != obj {
						t.Errorf("%s bound to %v, want %v", n.Name, c.Uses[n], obj)
					}
					if obj.Type() == types.Typ[types.Int] {
						want = types.Int
					}
				case *ast.BasicLit:
					want = types.Int
				case *ast.ParenExpr:
					want = c.Types[n.X]
				case *ast.UnaryExpr:
					if n.Op == token.SUB {
						want = types.Int
					}
				case *ast.BinaryExpr:
					if n.Op == token.ADD || n.Op == token.SUB {
						want = types.Int
					}
				}
				if c.Types[e] != want {
					t.Errorf("%v: kind %v, want %v", e, c.Types[e], want)
				}
			}
		})
	}
}

func TestCheckInvalid(t *testing.T) {
	sig := signature(t, "(x, счёт int, ok bool) (r int) {local := global; _ = local; return x}")
	shadow := signature(t, "(true, false int) (r bool)")
	named := signature(t, "(x int) (true bool)")
	for _, tc := range []struct {
		sig    *types.Signature
		d      Directive
		text   string
		offset int
	}{
		{sig, Requires, "x == r", 5},
		{sig, Ensures, "result == x", 0},
		{sig, Requires, "ok && missing", 6},
		{sig, Ensures, "local", 0},
		{sig, Requires, "global", 0},
		{sig, Ensures, "_", 0},
		{shadow, Requires, "true", 0},
		{shadow, Ensures, "!false", 1},
		{named, Requires, "true", 0},
		{sig, Requires, "x + true", 4},
		{sig, Ensures, "x == ok", 5},
		{sig, Requires, "x + 1", 0},
		{sig, Ensures, "ok != x", 6},
		{sig, Requires, "-ok == x", 1},
		{sig, Ensures, "ok - x == 0", 0},
		{sig, Requires, "x < ok", 4},
		{sig, Ensures, "false <= x", 0},
		{sig, Ensures, "true > false", 0},
		{sig, Ensures, "счёт >= ok", len("счёт >= ")},
		{sig, Requires, "!x", 1},
		{sig, Requires, "ok && 1", 6},
		{sig, Ensures, "x || ok", 0},
		{sig, Ensures, "true || !x", 9},
	} {
		t.Run(tc.text, func(t *testing.T) {
			start, fs := source(t, tc.text)
			expr, err := Parse(tc.text, start, fs)
			if err != nil {
				t.Fatal(err)
			}
			c, err := Check(expr, tc.d, tc.sig, fs)
			want := fs.PositionFor(start+token.Pos(tc.offset), false)
			bad, ok := err.(*Invalid)
			if c != nil || !ok || bad.Pos != want || bad.Msg == "" {
				t.Fatalf("got %v, %v; want Invalid at %v", c, err, want)
			}
		})
	}
}

func TestReadTypes(t *testing.T) {
	sig := signature(t, "(s []int, p *int, x int)(r bool)")
	for _, text := range []string{"s==nil", "nil!=p", "nil!=(s) && x<len(s)", "r==(s[x]==*p)", "(len)(s)>0", "len(s)+1>9223372036854775808"} {
		start, fs := source(t, text)
		x, err := Parse(text, start, fs)
		if err != nil {
			t.Fatal(err)
		}
		c, err := Check(x, Ensures, sig, fs)
		if err != nil {
			t.Fatal(text, err)
		}
		for node := range ast.Preorder(c.Expr) {
			if id, ok := node.(*ast.Ident); ok && (id.Name == "nil" || id.Name == "len") && c.Uses[id] != types.Universe.Lookup(id.Name) {
				t.Fatal(c.Uses)
			}
		}
	}
	for _, text := range []string{"len(x)>0", "len(p)>0", "len(nil)>0", "nil==nil", "nil==x", "p==p", "s!=s", "s==p", "!p", "nil", "s[p]==0", "x[0]==0", "s[false]==0", "p[1]==0", "*s==0", "*x==0", "*nil==0", "x*1==0", "len()==0", "len(s,x)==0", "len(s... )>0", "s[:]==nil", "cap(s)>0"} {
		start, fs := source(t, text)
		x, err := Parse(text, start, fs)
		if err == nil {
			_, err = Check(x, Ensures, sig, fs)
		}
		if e, ok := err.(*Invalid); !ok || e.Pos.Line != 3 {
			t.Fatal(text, err)
		}
	}
}
