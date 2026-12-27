package concrete

import (
	"context"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/targets"
)

func load(t *testing.T, arch, src string) targets.Function {
	t.Helper()
	dir := "../../examples/allocate"
	if src != "" {
		dir = t.TempDir()
		for name, data := range map[string]string{"go.mod": "module example.org\ngo 1.26.0\n", "f.go": "package p\n" + src} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOFLAGS=", "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off")}
	report := targets.Collect(loader.Load(t.Context(), cfg, "."))
	if report.Incomplete() || len(report.Functions) != 1 || report.Functions[0].Status != targets.Ready {
		t.Fatalf("%+v", report)
	}
	f := report.Functions[0]
	if f.IntBits != map[string]int{"386": 32, "amd64": 64}[arch] {
		t.Fatal(f.IntBits)
	}
	return f
}

func run(t *testing.T, f targets.Function, in ...Value) Execution {
	t.Helper()
	got, err := Evaluate(t.Context(), f, in)
	if err != nil {
		t.Fatalf("%s/%d %v: %v", f.Decl.Name, f.IntBits, in, err)
	}
	return got
}

func TestAllocate(t *testing.T) {
	for _, arch := range []string{"386", "amd64"} {
		f := load(t, arch, "")
		m := int64(1)<<(f.IntBits-1) - 1
		branch := f.Decl.Body.List[0].(*ast.IfStmt)
		for _, tc := range []struct {
			used, limit, amount, want int64
			reject                    bool
		}{
			{8, 10, 2, 10, false}, {8, 10, 5, 8, true}, {8, 10, 0, 8, false}, {0, 0, 0, 0, false}, {0, m, m, m, false}, {m, m, 1, m, true},
		} {
			got := run(t, f, Integer(tc.used), Integer(tc.limit), Integer(tc.amount))
			ret := f.Decl.Body.List[1]
			if tc.reject {
				ret = branch.Body.List[0]
			}
			if got.Return != ret || got.Results[0] != Integer(tc.want) || !slices.Equal(got.Path, []Branch{{branch, tc.reject}}) || !slices.Equal(got.Requires, []bool{true, true, true}) || !slices.Equal(got.Ensures, []bool{true, true, true, true}) {
				t.Errorf("%s %+v: %+v", arch, tc, got)
			}
		}
	}
}

func TestArithmetic(t *testing.T) {
	for _, arch := range []string{"386", "amd64"} {
		f := load(t, arch, `//proof:requires x >= 0
//proof:requires x < 0
//proof:ensures r == x + 1
//proof:ensures r == x - 1
//proof:ensures r == -x
//proof:ensures 99999999999999999999999999999 + x - 99999999999999999999999999999 == x
//proof:ensures x - 1 < x && -x + x == 0 && x + 1 > x
func F(x, op int)(r int){
 if op == 0 {return x + 1}
 if op == 1 {return x - 1}
 if op == 2 {return -x}
 if (x + 1) < 0 && x > 0 {return 1}
 if x - 1 > 0 && -x < 0 {return 2}
 return x + (18446744073709551616 - 18446744073709551615)
}`)
		m := int64(1)<<(f.IntBits-1) - 1
		l := -m - 1
		for _, tc := range []struct {
			x, op, want int64
			eq          []bool
		}{
			{m, 0, l, []bool{false, false, false}}, {l, 1, m, []bool{false, false, false}}, {l, 2, l, []bool{false, false, false}},
			{m, 3, 1, []bool{false, false, false}}, {l, 3, 2, []bool{false, false, false}},
			{0, 3, 1, []bool{true, false, false}}, {0, 1, -1, []bool{false, true, false}}, {1, 2, -1, []bool{false, false, true}},
		} {
			got := run(t, f, Integer(tc.x), Integer(tc.op))
			if got.Results[0] != Integer(tc.want) || !slices.Equal(got.Requires, []bool{tc.x >= 0, tc.x < 0}) || !slices.Equal(got.Ensures, append(tc.eq, true, true)) {
				t.Errorf("%s %+v: %+v", arch, tc, got)
			}
		}
	}
}

func TestBranches(t *testing.T) {
	f := load(t, "386", `//proof:ensures r != true
//proof:ensures r == (true || b) && !false
func F(true, b bool)(r bool){
 if true {
 if !b { { return !true } }
 } else if b {return b != true} else {return false}
 return true == b
}`)
	outer := f.Decl.Body.List[0].(*ast.IfStmt)
	inner := outer.Body.List[0].(*ast.IfStmt)
	other := outer.Else.(*ast.IfStmt)
	for _, tc := range []struct {
		a, b, want bool
		path       []Branch
		ret        ast.Stmt
	}{
		{true, false, false, []Branch{{outer, true}, {inner, true}}, inner.Body.List[0].(*ast.BlockStmt).List[0]},
		{true, true, true, []Branch{{outer, true}, {inner, false}}, f.Decl.Body.List[1]},
		{false, true, true, []Branch{{outer, false}, {other, true}}, other.Body.List[0]},
		{false, false, false, []Branch{{outer, false}, {other, false}}, other.Else.(*ast.BlockStmt).List[0]},
	} {
		got := run(t, f, Boolean(tc.a), Boolean(tc.b))
		if got.Return != tc.ret || !slices.Equal(got.Path, tc.path) || got.Results[0] != Boolean(tc.want) || !slices.Equal(got.Ensures, []bool{tc.want != tc.a, tc.want == (tc.a || tc.b)}) {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}

func TestValidation(t *testing.T) {
	f := load(t, "386", `//proof:ensures r == x + 1
func F(x int)(r int){return x+1}`)
	for _, in := range [][]Value{nil, {{}}, {Boolean(false)}, {Integer(1), Integer(2)}, {Integer(1 << 31)}, {Integer(-1<<31 - 1)}} {
		if _, err := Evaluate(t.Context(), f, in); err == nil {
			t.Errorf("accepted %v", in)
		}
	}
	in := []Value{Integer(7)}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Evaluate(ctx, f, in); err != context.Canceled {
		t.Fatal(err)
	}
	ctx, cancel = context.WithDeadline(t.Context(), time.Time{})
	defer cancel()
	if _, err := Evaluate(ctx, f, in); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	got, err := evaluate(t.Context(), f, in, 4)
	if err != nil || got.Results[0] != Integer(-8) || !slices.Equal(got.Ensures, []bool{false}) {
		t.Fatal(got, err)
	}
	f.IntBits = 4
	if _, err := Evaluate(t.Context(), f, in); err == nil {
		t.Fatal("accepted model width")
	}
	f.IntBits = 32
	f.Status = targets.Unknown
	if _, err := Evaluate(t.Context(), f, in); err == nil {
		t.Fatal("accepted unknown")
	}
}

func TestAllocateDefects(t *testing.T) {
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.TrimPrefix(string(data), "package allocate")
	for _, arch := range []string{"386", "amd64"} {
		m := map[string]int64{"386": 1<<31 - 1, "amd64": 1<<63 - 1}[arch]
		for _, tc := range []struct {
			old, new                  string
			used, limit, amount, want int64
			taken                     bool
			ensures                   []bool
		}{
			{"amount > limit-used {", "amount >= limit-used {", 8, 10, 2, 8, true, []bool{true, true, false, true}},
			{"return used\n", "return used + amount\n", 8, 10, 5, 13, true, []bool{false, true, true, false}},
			{"amount > limit-used {", "used + amount > limit {", m, m, 1, -m - 1, false, []bool{true, false, true, false}},
		} {
			f := load(t, arch, strings.Replace(src, tc.old, tc.new, 1))
			got := run(t, f, Integer(tc.used), Integer(tc.limit), Integer(tc.amount))
			if len(got.Path) != 1 || got.Path[0].Taken != tc.taken || got.Results[0] != Integer(tc.want) || !slices.Equal(got.Ensures, tc.ensures) {
				t.Errorf("%s %s %v: %+v", arch, tc.new, tc, got)
			}
		}
	}
}

func TestRecordReplay(t *testing.T) {
	f := load(t, "386", `type Label string
type Flag bool
type Entry struct { Key Label; Active Flag }
type Request struct { Empty struct{}; A, B Entry }
//proof:requires x.A.Active
//proof:ensures r == x.A.Key
//proof:ensures r == x.B.Key
func Pick(x Request, y Entry)(r Label) {
    if x.A.Active && x.A.Key != y.Key {return x.A.Key}
    return x.B.Key
}`)
	for _, other := range []string{"\xff", "�", ""} {
		for _, active := range []bool{false, true} {
			in := []Value{String("\xff"), Boolean(active), String(""), Boolean(!active), String(other), Boolean(false)}
			e := run(t, f, in...)
			taken := active && "\xff" != other
			if !slices.Equal(e.Requires, []bool{active}) || !slices.Equal(e.Ensures, []bool{taken, !taken}) ||
				len(e.Path) != 1 || e.Path[0].Taken != taken || e.Results[0] != map[bool]Value{true: in[0], false: in[2]}[taken] {
				t.Fatal(in, e)
			}
		}
	}
	mixed := String("")
	mixed.Int = 1
	for _, bad := range []Value{Boolean(false), Integer(0), mixed} {
		in := []Value{bad, Boolean(true), String(""), Boolean(false), String(""), Boolean(false)}
		if _, err := Evaluate(t.Context(), f, in); err == nil {
			t.Fatalf("accepted malformed field %+v", bad)
		}
	}
}
