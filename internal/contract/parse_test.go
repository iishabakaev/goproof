package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func source(t *testing.T, text string) (token.Pos, *token.FileSet) {
	t.Helper()
	const prefix = "package p\n//line other.go:70\n\t//proof:ensures\t"
	fset := token.NewFileSet()
	fset.AddFile("previous.go", -1, 80)
	f, err := parser.ParseFile(fset, "input.go", prefix+strings.NewReplacer("\n", " ", "\uFEFF", "   ").Replace(text)+"\nfunc f() {}\n", parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	start := f.Comments[0].List[1].Pos() + token.Pos(len("//proof:ensures\t"))
	if fset.Position(start).Line != 70 {
		t.Fatal("missing line directive")
	}
	return start, fset
}

func TestParse(t *testing.T) {
	for _, text := range []string{"s[0]", "(*p).X", "len(s)", "p!=nil", "p.a.b", "(`a b` == \"a b\")", "0", "true", "false", "(-x + 0)", "!ok", "a-b-c", "a+b <= c && ok || !ok", "a < b", "a > b", "a >= b", "a == b", "a != b", "x + true", "x == ok", "x + 1"} {
		start, fs := source(t, text)
		expr, err := Parse(text, start, fs)
		if err != nil {
			t.Errorf("%q: %v", text, err)
			continue
		}
		if expr.Pos() != start || expr.End() != start+token.Pos(len(text)) {
			t.Errorf("%q: wrong span", text)
		}
		switch text {
		case "a-b-c":
			if expr.(*ast.BinaryExpr).X.(*ast.BinaryExpr).OpPos != start+1 {
				t.Error("expected (a-b)-c")
			}
		case "a+b <= c && ok || !ok":
			or := expr.(*ast.BinaryExpr)
			and := or.X.(*ast.BinaryExpr)
			le := and.X.(*ast.BinaryExpr)
			add := le.X.(*ast.BinaryExpr)
			if or.Op != token.LOR || and.Op != token.LAND || le.Op != token.LEQ || add.Op != token.ADD || or.Y.(*ast.UnaryExpr).Op != token.NOT || le.OpPos != start+4 {
				t.Error("wrong precedence or position")
			}
		}
	}
}

func TestLiteralAndPositions(t *testing.T) {
	digits := strings.Repeat("9", 100)
	text := "(число == -" + digits + ")"
	start, fs := source(t, text)
	expr, err := Parse(text, start, fs)
	if err != nil {
		t.Fatal(err)
	}
	paren := expr.(*ast.ParenExpr)
	eq := paren.X.(*ast.BinaryExpr)
	neg := eq.Y.(*ast.UnaryExpr)
	lit := neg.X.(*ast.BasicLit)
	if lit.Value != digits {
		t.Fatal(lit.Value)
	}
	for part, pos := range map[string]token.Pos{"(": paren.Lparen, ")": paren.Rparen, "число": eq.X.Pos(), "==": eq.OpPos, "-": neg.OpPos, digits: lit.Pos()} {
		if pos != start+token.Pos(strings.Index(text, part)) {
			t.Errorf("%s: %v", part, fs.PositionFor(pos, false))
		}
	}
}

func TestInvalid(t *testing.T) {
	for text, offset := range map[string]int{
		"": 0, "01": 0, "1_000": 0, "0x10": 0, "0b11": 0, "0o7": 0, "1.0": 0, "'a'": 0,
		`"\q"`: 2, "\x60open": 0,
		"x.": 2, "x[:]": 2, "x = y": 2, "f()": 1, "old(x)": 3, "x * y": 2, "x / y": 2, "+x": 0, "x // comment": 2, "x /* c */": 2,
		"x y": 2, "x; y": 1, "x;": 1, "x +": 3, "(x": 2, "x\ny": 1, "\uFEFFx": 0,
		"число\t* 2": len("число\t"), "число\t+ )": len("число\t+ "),
	} {
		start, fs := source(t, text)
		expr, err := Parse(text, start, fs)
		e, ok := err.(*Invalid)
		if !ok || expr != nil || e.Msg == "" {
			t.Errorf("%q: got %v, %v", text, expr, err)
			continue
		}
		if e.Pos.Filename != "input.go" || e.Pos.Line != 3 || e.Pos.Column != 1+len("\t//proof:ensures\t")+offset {
			t.Errorf("%q: %v", text, e)
		}
	}
}

func TestReadPositions(t *testing.T) {
	const text = "len(вход.Данные) > 0 && (*вход.Данные[я]).Число != 0"
	start, fs := source(t, text)
	expr, err := Parse(text, start, fs)
	if err != nil {
		t.Fatal(err)
	}
	for node := range ast.Preorder(expr) {
		var at token.Pos
		var want string
		switch n := node.(type) {
		case *ast.IndexExpr:
			at, want = n.Lbrack, "["
		case *ast.StarExpr:
			at, want = n.Star, "*"
		case *ast.CallExpr:
			at, want = n.Lparen, "("
		case *ast.SelectorExpr:
			if n.Sel.Name == "Число" {
				at, want = n.Sel.Pos(), "Число"
			}
		}
		if want != "" && at != start+token.Pos(strings.Index(text, want)) {
			t.Fatal(want, fs.PositionFor(at, false))
		}
	}
}
