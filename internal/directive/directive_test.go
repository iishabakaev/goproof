package directive

import (
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"strings"
	"testing"
)

func scanSource(t *testing.T, src string) (*token.FileSet, *ast.File, map[*ast.FuncDecl][]Directive, []Invalid) {
	t.Helper()
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "sample.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	contracts, invalid := Scan(fs, file, []byte(src))
	return fs, file, contracts, invalid
}

func TestAllocate(t *testing.T) {
	raw, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	formatted, err := format.Source(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"used >= 0", "limit >= used", "amount >= 0", "result <= limit", "result >= used", "amount > limit-used || result == used+amount", "amount <= limit-used || result == used"}
	for name, src := range map[string][]byte{"original": raw, "gofmt": formatted} {
		t.Run(name, func(t *testing.T) {
			fs, file, contracts, bad := scanSource(t, string(src))
			ds := contracts[file.Decls[0].(*ast.FuncDecl)]
			if len(bad) != 0 || len(ds) != len(want) {
				t.Fatalf("contracts %v, invalid %v", contracts, bad)
			}
			for i, d := range ds {
				kind := Requires
				if i >= 3 {
					kind = Ensures
				}
				prefix := "//proof:" + string(kind) + " "
				p, q := fs.PositionFor(d.Pos, false), fs.PositionFor(d.ExprPos, false)
				if d.Kind != kind || d.Expr != want[i] || d.Text != prefix+want[i] || p.Line != 5+i || p.Column != 1 || q.Line != p.Line || q.Column != 1+len(prefix) {
					t.Errorf("directive %d: %+v at %v, expression at %v", i, d, p, q)
				}
			}
		})
	}
}

func TestOrderAndPositions(t *testing.T) {
	src := "package p\r\n//line other.go:88\r\n\t//proof:ensures \t я == 1\r\n//\r\n//proof:requires\ttrue\r\nfunc F() {}"
	fs, file, contracts, bad := scanSource(t, src)
	ds := contracts[file.Decls[0].(*ast.FuncDecl)]
	if len(bad) != 0 || len(ds) != 2 || ds[0].Kind != Ensures || ds[1].Kind != Requires || ds[1].Expr != "true" {
		t.Fatalf("%v %v", ds, bad)
	}
	p := fs.PositionFor(ds[0].ExprPos, false)
	if ds[0].Expr != "я == 1" || p.Line != 3 || p.Offset != strings.Index(src, "я") {
		t.Fatalf("%v at %v", ds, p)
	}
}

func TestInvalid(t *testing.T) {
	const fn = "\nfunc F() {}"
	for _, tc := range []struct {
		name, src, hint string
		attached        bool
	}{
		{"unknown", "//proof:enures true" + fn, "неизвестное", true},
		{"case", "//proof:Ensures true" + fn, "неизвестное", true},
		{"separator", "//proof:ensures(true)" + fn, "пробел", true},
		{"empty", "//proof:ensures \t" + fn, "пустое", true},
		{"detached", "//proof:ensures true\n" + fn, "документации", false},
		{"body", "func F(){\n //proof:ensures true\n}", "внутри", true},
		{"trailing", "var x int //proof:ensures true" + fn, "отдельную", false},
		{"block", "/*proof:ensures true */" + fn, "блочный", true},
		{"multiline", "/*\n //proof:ensures true\n*/" + fn, "блочный", true},
		{"space", "// proof:ensures true" + fn, "//proof:", true},
		{"goRequires", "//go:requires true" + fn, "//proof:", true},
		{"goEnsures", "//go:ensures true" + fn, "//proof:", true},
		{"requiresOnly", "//proof:requires true" + fn, "нужно", true},
		{"noFunctions", "//proof:oops", "неизвестное", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "package p\n" + tc.src
			fs, file, contracts, bad := scanSource(t, src)
			if len(contracts) != 0 || len(bad) != 1 {
				t.Fatalf("%v %v", contracts, bad)
			}
			b := bad[0]
			if !strings.Contains(b.Message, tc.hint) || fs.PositionFor(b.Pos, false).Offset != strings.Index(src, "/") || (b.Func != nil) != tc.attached || tc.attached && b.Func != file.Decls[0] {
				t.Fatalf("%+v at %v", b, fs.Position(b.Pos))
			}
		})
	}
}

func TestIndependentFunctions(t *testing.T) {
	_, file, contracts, bad := scanSource(t, `package p
//proof:ensures true
//proof:oops false
func Bad(){}
/* Example: //proof:ensures true */
//prof:ensures true
func Plain(){}
//proof:ensures true
func Good(){}
//proof:ensures true
func Broken(){
 //proof:requires true
}
`)
	if len(contracts) != 1 || len(contracts[file.Decls[2].(*ast.FuncDecl)]) != 1 || len(bad) != 2 || bad[0].Func != file.Decls[0] || bad[1].Func != file.Decls[3] {
		t.Fatalf("%v %v", contracts, bad)
	}
}

func TestDirectiveBytes(t *testing.T) {
	for _, end := range []string{"\n", "\r\n"} {
		prefix := "package p" + end + "//line fake.go:90" + end + "// обычный\r текст" + end
		suffix := end + "func F() {}"
		const valid = "\t//proof:ensures\tя == 10"
		fs, file, contracts, bad := scanSource(t, prefix+valid+suffix)
		ds := contracts[file.Decls[0].(*ast.FuncDecl)]
		if len(bad) != 0 || len(ds) != 1 || ds[0].Expr != "я == 10" || fs.PositionFor(ds[0].ExprPos, false).Column != 18 {
			t.Fatalf("%q: %v %v", end, ds, bad)
		}
		for _, line := range []string{
			"//proof:ensures r == 1\r0",
			"//proof:ensures r == \rmissing",
			"//pro\rof:ensures true",
			"//proof:en\rsures true",
			"//proof:ensures na\rme",
			"\t//proof:ensures\tя =\r= 1\r0",
		} {
			fs, file, contracts, bad := scanSource(t, prefix+line+suffix)
			if len(contracts) != 0 || len(bad) != 1 || bad[0].Func != file.Decls[0] {
				t.Fatalf("%q: %v %v", line, contracts, bad)
			}
			pos := fs.PositionFor(bad[0].Pos, false)
			if pos.Line != 4 || pos.Column != strings.IndexByte(line, '\r')+1 {
				t.Fatalf("%q: %v", line, pos)
			}
		}
	}
	for _, tail := range []string{"", "\r"} {
		fs, _, _, bad := scanSource(t, "package p\n//proof:ensures true"+tail)
		want := 1 // Без func директива оторвана.
		if tail != "" {
			want = 21
		}
		if len(bad) != 1 || fs.PositionFor(bad[0].Pos, false).Column != want {
			t.Fatalf("%q: %v", tail, bad)
		}
	}
}

func TestSafe(t *testing.T) {
	const pre = "package p\r\n//line other.go:98\r\n"
	const fn = "func F()(r int){return}"
	fs, f, ds, issues := scanSource(t, pre+"//proof:requires true\r\n\t//proof:safe \t\r\n//proof:ensures true\r\n"+fn)
	got := ds[f.Decls[0].(*ast.FuncDecl)]
	if len(issues) != 0 || len(got) != 3 || got[1].Kind != Safe || got[1].Expr != "" || got[1].ExprPos.IsValid() {
		t.Fatal(got, issues)
	}
	if p := fs.PositionFor(got[1].Pos, false); p.Line != 4 || p.Column != 2 {
		t.Fatal(p)
	}
	for _, src := range []string{
		"//proof:safe 1\n" + fn, "//proof:safe // extra\n" + fn, "//proof:safe\n\n" + fn,
		"//proof:safe\n//proof:ensures true\n//proof:safe\n" + fn,
		"//go:safe\n" + fn, "// proof:safe\n" + fn, "/*proof:safe*/\n" + fn,
		"var x int //proof:safe\n" + fn, "func F(){\n//proof:safe\n}", "//proof:sa\rfe\n" + fn,
	} {
		fs, _, valid, bad := scanSource(t, pre+src)
		if len(bad) != 1 || len(valid) != 0 || !bad[0].Pos.IsValid() {
			t.Fatal(src, valid, bad)
		}
		if strings.Count(src, "//proof:safe") == 2 && fs.PositionFor(bad[0].Pos, false).Line != 5 {
			t.Fatal(bad)
		}
	}
}
