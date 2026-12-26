package targets

import (
	"errors"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/loader"
)

func fixture(t *testing.T, files map[string]string) loader.Config {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.org\ngo 1.26.0\n"
	for path, src := range files {
		name := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return loader.Config{Dir: dir, Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0", "GOARCH=386", "GOOS=linux")}
}

func TestAllocate(t *testing.T) {
	r := Collect(loader.Load(t.Context(), loader.Config{}, "../../examples/allocate"))
	if r.Incomplete() || r.NoTargets() || len(r.Functions) != 1 {
		t.Fatalf("%+v", r)
	}
	f := r.Functions[0]
	if f.Status != Ready || len(f.Requires) != 3 || len(f.Goals) != 4 || f.IntBits != int(f.Package.TypesSizes.Sizeof(types.Typ[types.Int])*8) {
		t.Fatalf("%+v", f)
	}
	file := f.Package.Files[0]
	for i, c := range append(f.Requires, f.Goals...) {
		line := i + 5
		text := strings.Split(string(file.Source), "\n")[line-1]
		offset := strings.Index(string(file.Source), text)
		if c.Position.Line != line || c.Position.Column != 1 || c.Directive.Text != text || c.Key != (Key{"github.com/iishabakaev/goproof/examples/allocate", "Allocate", file.Name, offset}) || c.Checked.Types[c.Checked.Expr] != types.Bool {
			t.Fatalf("line %d: %+v", line, c)
		}
	}
	c := f.Goals[0]
	expr := c.Checked.Expr.(*ast.BinaryExpr)
	if c.Directive.Expr != "result <= limit" || c.Checked.Uses[expr.X.(*ast.Ident)] != f.Signature.Results().At(0) || c.Checked.Uses[expr.Y.(*ast.Ident)] != f.Signature.Params().At(1) {
		t.Fatal(c)
	}
}

func TestFunctions(t *testing.T) {
	cfg := fixture(t, map[string]string{"p.go": `package p
//line fake.go:90
//proof:ensures r == x
//proof:ensures missing
func Bad(x int)(r int){ panic(x) }
//proof:ensures true
//proof:enures true
func Typo()(r bool){return true}
//proof:ensures r == x
func Body(x int)(r int){panic(x)}
//proof:ensures r == x
func Signature(x uint)(r uint){return x}
func Skip(){for {}}
//proof:ensures r == x
func Good(x bool)(r bool){return x}
//proof:ensures r ==
func Syntax()(r int){return 0}
//proof:ensures r
func WrongType()(r int){return 0}
`})
	r := Collect(loader.Load(t.Context(), cfg))
	want := []Status{Invalid, Invalid, Unknown, Unknown, Skipped, Ready, Invalid, Invalid}
	if r.Incomplete() || r.NoTargets() || len(r.Functions) != len(want) {
		t.Fatalf("%+v", r)
	}
	for i, f := range r.Functions {
		if f.Status != want[i] || f.IntBits != 32 || len(f.Requires) != 0 {
			t.Fatalf("%+v", f)
		}
		switch f.Status {
		case Invalid:
			if len(f.Goals) != 0 || len(f.Diagnostics) != 1 {
				t.Fatal(f)
			}
		case Unknown:
			if len(f.Goals) != 1 || len(f.Diagnostics) != 1 || (f.Goals[0].Checked == nil) != (i == 3) {
				t.Fatal(f)
			}
		case Ready:
			if len(f.Goals) != 1 || f.Goals[0].Checked == nil {
				t.Fatal(f)
			}
		case Skipped:
			if len(f.Goals)+len(f.Diagnostics) != 0 {
				t.Fatal(f)
			}
		}
	}
	for i, line := range map[int]int{0: 4, 1: 7, 2: 10, 3: 12} {
		pos := r.Functions[i].Diagnostics[0].Position
		if filepath.Base(pos.Filename) != "p.go" || pos.Line != line || i == 0 && pos.Column != 17 {
			t.Fatal(pos)
		}
	}
}

func TestSignatureSelectorCalls(t *testing.T) {
	const src = `package p
import lib "example.org/dep"
//proof:ensures true
func Chain(x lib.T) (r int) { return x.Next().Read() }
//proof:ensures true
func Package(x lib.T) (r int) { return (lib.Pick)() }
//proof:ensures true
func Generic(x lib.T) (r int) { return lib.Id[int](x.Read()) }
//proof:ensures true
func Pair(x lib.T) (r int) { return lib.First[int, int](1, 2) }
//proof:ensures true
func SkipNonCalls(x lib.T) (r int) {
	_ = lib.N(x.Value)
	_ = x.Next
	_ = lib.T.Read
	_ = lib.List[0]()
	return (x.Read)()
}
//proof:ensures true
func Shadow(x lib.T) (r int) { lib := x; return lib.Pick() }
//proof:ensures true
func Body(x int) (r int) { return lib.Pick() }
//proof:ensures true
//proof:ensures r ==
func Syntax(x lib.T) (r int) { return x.Read() }
//proof:enures true
func Typo(x lib.T) (r int) { return x.Read() }
func Plain(x lib.T) int { return x.Read() }
`
	cfg := fixture(t, map[string]string{
		"p.go": src,
		"dep/dep.go": `package dep
type N int
type T struct { Value int; Pick func() int }
func (x T) Next() T { return x }
func (x T) Read() int { return x.Value }
func Pick() int { return 0 }
func Id[A any](x A) A { return x }
func First[A, B any](x A, y B) A { return x }
var List []func() int
`,
	})
	r := Collect(loader.Load(t.Context(), cfg))
	want := []struct {
		name         string
		status       Status
		goals, diags int
		call         string
	}{
		{"Chain", Unknown, 1, 2, "Next"},
		{"Package", Unknown, 1, 2, "Pick"},
		{"Generic", Unknown, 1, 2, "Id"},
		{"Pair", Unknown, 1, 2, "First"},
		{"SkipNonCalls", Unknown, 1, 2, "Read"},
		{"Shadow", Unknown, 1, 1, ""},
		{"Body", Unknown, 1, 1, ""},
		{"Syntax", Invalid, 0, 1, ""},
		{"Typo", Invalid, 0, 1, ""},
		{"Plain", Skipped, 0, 0, ""},
	}
	if r.Incomplete() || len(r.Functions) != len(want) {
		t.Fatal(r)
	}
	for i, w := range want {
		f := r.Functions[i]
		if f.Decl.Name.Name != w.name || f.Status != w.status || len(f.Goals) != w.goals || len(f.Diagnostics) != w.diags {
			t.Errorf("want %+v, got %+v", w, f)
			continue
		}
		if w.call != "" && !strings.Contains(f.Diagnostics[1].Message, "вызов "+w.call+" ") {
			t.Errorf("%s: want %s, got %+v", w.name, w.call, f.Diagnostics)
		}
		if w.goals > 0 && (f.Goals[0].Checked != nil) != (w.name == "Body") {
			t.Errorf("%s: unexpected contract type check", w.name)
		}
		if w.name == "Body" && f.Diagnostics[0].Message != "вызовы и преобразования не поддерживаются" {
			t.Error(f.Diagnostics)
		}
	}
}

func TestRootsAndTags(t *testing.T) {
	cfg := fixture(t, map[string]string{
		"good/p.go":   "package good\nfunc Skip(){for{}}",
		"good/tag.go": "//go:build extra\n\npackage good\n//proof:ensures true\nfunc F()(r int){return 1}",
		"bad/p.go":    "package bad\nvar _ = missing",
		"other/p.go":  "package other\n//proof:ensures true\n\nfunc G(){}",
	})
	load := func(pattern string) Report { return Collect(loader.Load(t.Context(), cfg, pattern)) }
	if r := load("./good"); !r.NoTargets() || len(r.Functions) != 1 {
		t.Fatal(r)
	}
	if r := load("./bad"); !r.Incomplete() || r.NoTargets() {
		t.Fatal(r)
	}
	if r := load("./other"); r.Incomplete() || r.NoTargets() || len(r.FileInvalid) != 1 || r.FileInvalid[0].Position.Line != 2 || r.Functions[0].Status != Skipped {
		t.Fatal(r)
	}
	cfg.Tags = []string{"extra"}
	if r := load("./good"); r.NoTargets() || r.Incomplete() || len(r.Functions) != 2 || r.Functions[1].Status != Ready {
		t.Fatal(r)
	}
	r := load("./...")
	if !r.Incomplete() || r.NoTargets() || len(r.Functions) != 3 || len(r.FileInvalid) != 1 || r.FileInvalid[0].Package != "example.org/other" {
		t.Fatal(r)
	}
	for _, f := range r.Functions {
		if f.Status == Ready && f.Package.Path == "example.org/good" && len(f.Goals) == 1 {
			return
		}
	}
	t.Fatal(r)
}

func TestDriverError(t *testing.T) {
	r := Collect(loader.Result{Errors: []error{errors.New("driver")}})
	if !r.Incomplete() || r.NoTargets() {
		t.Fatal(r)
	}
}

func TestOnlyInvalid(t *testing.T) {
	cfg := fixture(t, map[string]string{"p.go": "package p\n//proof:requires x\nfunc F(x bool)(r bool){return x}"})
	r := Collect(loader.Load(t.Context(), cfg))
	if r.Incomplete() || r.NoTargets() || len(r.Functions) != 1 || r.Functions[0].Status != Invalid {
		t.Fatal(r)
	}
}

func TestDirectiveBytes(t *testing.T) {
	for _, tc := range []struct {
		line    string
		column  int
		message string
	}{
		{"//proof:ensures r == 1\r0", 23, "возврат каретки"},
		{"//proof:ensures r == \rmissing", 22, "возврат каретки"},
		{"//proof:ensures r == missing", 22, "unknown name"},
		{"//proof:req\ruires x >= 0", 12, "возврат каретки"},
	} {
		src := "package p\r\n" + tc.line + "\r\n//proof:ensures r == x\r\nfunc F(x int)(r int){return x}\r\n" +
			"//proof:ensures r == 10\r\nfunc G()(r int){return 10}"
		cfg := fixture(t, map[string]string{"p.go": src})
		r := Collect(loader.Load(t.Context(), cfg, "."))
		if r.Incomplete() || len(r.Functions) != 2 || len(r.FileInvalid) != 0 {
			t.Fatal(r)
		}
		f, g := r.Functions[0], r.Functions[1]
		if f.Status != Invalid || len(f.Goals) != 0 || len(f.Diagnostics) != 1 || g.Status != Ready || len(g.Goals) != 1 {
			t.Fatalf("%q: %v", tc.line, r.Functions)
		}
		d := f.Diagnostics[0]
		if d.Position.Line != 2 || d.Position.Column != tc.column || !strings.Contains(d.Message, tc.message) {
			t.Fatalf("%q: %v", tc.line, d)
		}
	}
}
