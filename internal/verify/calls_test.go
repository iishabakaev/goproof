package verify

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/targets"
)

func callMatrix(t *testing.T, files map[string]string, check func(*testing.T, map[string]Result)) {
	t.Helper()
	requireZ3(t)
	for _, arch := range []string{"386", "amd64"} {
		fs := loadPackage(t, arch, files).Functions
		for i, solve := range []proof.Solve{nil, standalone} {
			t.Run(arch+"/"+[]string{"LIA", "BV"}[i], func(t *testing.T) {
				results := CheckAll(t.Context(), fs, 10*time.Second, solve)
				if len(results) != len(fs) {
					for _, f := range fs {
						if f.Status != targets.Ready {
							t.Log(f.Decl.Name, f.Status, f.Diagnostics)
						}
					}
					t.Fatal("expected all functions to be ready")
				}
				byName := make(map[string]Result)
				for i, r := range results {
					if r.Function.Decl != fs[i].Decl || len(r.Errors) != 0 {
						t.Fatalf("index %d: %s %v", i, r.Function.Decl.Name, r.Errors)
					}
					byName[r.Function.Decl.Name.Name] = r
				}
				check(t, byName)
			})
			slices.Reverse(fs)
		}
	}
}

func TestCallPreconditions(t *testing.T) {
	const helpers = `package p
//line virtual.go:800
//proof:requires n > 0
//proof:requires n < 10
//proof:ensures r == n-1
func last(n int)(r int){return n-1}
//proof:requires n > 0
//proof:ensures true
func empty(n int)(e E){return}
//proof:ensures r == (n > 0 && n < 10)
func valid(n int)(r bool){return n>0 && n<10}
//proof:ensures true
func normal(n int)(r int){if valid(n){return n}; return 7}
type E struct{}
type S struct{ A,B int }
`
	// All calls are checked even when the goal, an overwritten assignment
	// or a later branch makes the result immaterial.
	cases := []struct{ name, body, missing string }{
		{"and", "return 0<x && x<10 && last(x)>=0", ""},
		{"or", "return x<=0 || x>=10 || last(x)>=0", ""},
		{"negated", "return !(x<=0 || x>=10 || !(last(x)>=0))", ""},
		{"early", "if !valid(x){return false}; return last(x)>=0", ""},
		{"condition", "if valid(x) && last(x)>=0{return true};return false", ""},
		{"nested", "return last(normal(x))>=0", ""},
		{"unreachable", "if x<0 && x>0 {last(x)}; return true", ""},
		{"notEvaluated", "return true || last(x)>0", ""},
		{"beforeFirstBranch", "x=normal(x); x=last(x); return x>=0", ""},
		{"parallel", "x=1; x,_=0,last(x);return x==0", ""},
		{"discard", "last(1); _=empty(1); return true", ""},
		{"empty", "var _=empty(x);return true", "n > 0"},
		{"unused", "last(x); return true", "n > 0"},
		{"after", "a:=last(x); if !valid(x){return false};return a>=0", "n > 0"},
		{"overwrite", "x=last(x);x=1;return true", "n > 0"},
		{"wrongOrder", "return last(x)>=0 && valid(x)", "n > 0"},
		{"wrongOr", "return last(x)>=0 || !valid(x)", "n > 0"},
		{"firstOnly", "return x>0 && last(x)>=0", "n < 10"},
		{"join", "if x>0 {x=1} else {x=0};return last(x)>=0", "n > 0"},
		{"arg", "return valid(last(x))", "n > 0"},
		{"literal", "_=S{B:last(10),A:last(0)}; return true", "n < 10"},
		{"negativeGuard", "if !valid(x){return last(x)>=0};return true", "n > 0"},
	}
	var src strings.Builder
	src.WriteString("package p\n//line fake.go:400\n")
	for _, c := range cases {
		fmt.Fprintf(&src, "//proof:ensures true\nfunc test%s(x int)(r bool){%s}\n", c.name, c.body)
	}
	src.WriteString(`//proof:requires x > 0 && x < 10
//proof:ensures r == x-1
func guarded(x int)(r int){return (last)(x)}
//proof:requires x <= 0
//proof:ensures r == x-1
//proof:ensures true
func bad(x int)(r int){return last(x)}
//proof:requires false
//proof:ensures true
func impossible(x int)(r int){return last(x)}
`)
	callMatrix(t, map[string]string{"a.go": src.String(), "z.go": helpers}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"last", "empty", "valid", "normal", "guarded"} {
			outcomes(t, m[name], Proven)
		}
		outcomes(t, m["bad"], Unknown, Unknown)
		outcomes(t, m["impossible"], Invalid)
		for i, c := range cases {
			r := m["test"+c.name]
			if c.missing == "" {
				outcomes(t, r, Proven)
				continue
			}
			outcomes(t, r, Unknown)
			var call *targets.CallError
			line := 3
			if c.missing == "n < 10" {
				line++
			}
			if c.name == "empty" {
				line = 7
			}
			if !errors.As(r.StopReason, &call) || filepath.Base(call.Position.Filename) != "a.go" || call.Position.Line != 4+i*2 ||
				!strings.Contains(call.Message, "requires "+c.missing) || !strings.Contains(call.Message, fmt.Sprintf("z.go:%d:1", line)) {
				t.Fatalf("%s: %v", c.name, r.StopReason)
			}
		}
	})
}

func TestCallValues(t *testing.T) {
	const use = `package p
//proof:ensures r == 7
//proof:ensures r == 8
func Weak()(r int){return seven()}
//proof:ensures a == x && b == (x > 0)
//proof:ensures a != x
func Early(x int)(a int,b bool){
 if a,b := (pair)(x); b {return a,b}
 return pair(x)
}
//proof:ensures a == x && b == (x > 0)
//proof:ensures !b
func Bind(x int)(a int,b bool){
 var y,ok = pair(x)
 x, _ = pair(y)
 a,b = pair(x)
 _,b = pair(a)
 if ok!=b {return 1,!ok}
 return
}
//proof:ensures r == (x > 0)
//proof:ensures !r
func Inner(x int)(r bool){return combine((pair(x)))}
//proof:requires x != y
//proof:ensures a == y && b == x
//proof:ensures a == x && b == y
func Swap(x,y int)(a,b int){x,y=both(x,y);return x,y}
//proof:ensures a == b && c == y
//proof:ensures a == c
func Repeat(x,y int)(a,b,c int){return ident(x),ident(x),ident(y)}
//proof:ensures v.A == x.A && v.B == "" && old == x.B && again == x.A
//proof:ensures v.B == x.B
func Copy(x S)(v S,old string,again int){
 orig:=x
 v,x.B=edit(x)
 old=orig.B
 again=box(v).A
 return
}
//proof:ensures a == x && b == x
//proof:ensures a != b
func Empty(x int)(a,b int){_,a,_,b=parts(x);return}
//proof:ensures true
//proof:ensures false
func None()(x,y E){return none()}
`
	const helpers = `package p
type S struct{A int; B string}
type E struct{}
//proof:ensures true
func seven()(r int){return 7}
//proof:ensures true
func pair(x int)(y int,ok bool){ if x>0{return x,true}; y=x;return }
//proof:ensures true
//proof:requires ok == (y > 0)
func combine(y int,ok bool)(r bool){return y>0 && ok}
//proof:ensures true
func both(x,y int)(a,b int){return y,x}
//proof:ensures true
func ident(y int)(x int){x,_=pair(y); return x}
//proof:ensures true
func edit(x S)(v S,old string){old=x.B; x.B=""; return x,old}
//proof:ensures true
func box(x S)(v S){return S{B:x.B,A:ident(x.A)}}
//proof:ensures true
func parts(x int)(a E,b int,c E,d int){b,d=x,x;return}
//proof:ensures true
func none()(a,b E){return}
`
	callMatrix(t, map[string]string{"a.go": use, "z.go": helpers}, func(t *testing.T, m map[string]Result) {
		for name, r := range m {
			switch name {
			case "Weak", "Early", "Bind", "Inner", "Swap", "Repeat", "Copy", "Empty", "None":
				outcomes(t, r, Proven, Violated)
			default:
				outcomes(t, r, Proven)
			}
		}
		w := m["Weak"].Goals[1].Witnesses[0]
		if w.Results[0].Value != concrete.Integer(7) || len(w.Path.Branches) != 0 {
			t.Fatal(w)
		}
		w = m["Copy"].Goals[1].Witnesses[0]
		if w.Inputs[0].Fields[1].Value.Bytes == "" || w.Results[0].Fields[1].Value.Bytes != "" || w.Results[1].Value != w.Inputs[0].Fields[1].Value {
			t.Fatal(w)
		}
		w = m["Swap"].Goals[1].Witnesses[0]
		if w.Inputs[1].Value != w.Results[0].Value || w.Inputs[0].Value != w.Results[1].Value {
			t.Fatal(w)
		}
	})
}

func TestCallStrings(t *testing.T) {
	const src = `package p
type Tag string
const marker Tag = "s1"
const same Tag = "\x73\x31"
//proof:ensures r != x
//proof:ensures r == x
func Root(x Tag)(r Tag){return middle(x)}
//proof:ensures true
func middle(x Tag)(r Tag){return bottom(x)}
//proof:ensures true
func bottom(x Tag)(r Tag){if x==marker{return same}; return "\xff"}
//proof:ensures true
func Risk(x Tag)(r Tag){return limit(x)}
//proof:requires x != "\xfe"
//proof:ensures true
func limit(x Tag)(r Tag){return x}
//proof:requires x != "" && y != "" && x != y && x != "s1" && y != "s1"
//proof:ensures a != b
//proof:ensures a == b
func Free(x,y Tag)(a,b Tag){return limitFree(x),limitFree(y)}
//proof:ensures true
func limitFree(x Tag)(a Tag){return x}
`
	callMatrix(t, map[string]string{"f.go": src}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Root"], Violated, Violated)
		if w := m["Root"].Goals[1].Witnesses[0]; w.Results[0].Value != concrete.String("\xff") || w.Inputs[0].Value == w.Results[0].Value {
			t.Fatal(w)
		}
		outcomes(t, m["middle"], Proven)
		outcomes(t, m["Risk"], Unknown)
		if !strings.Contains(m["Risk"].StopReason.Error(), `requires x != "\xfe"`) {
			t.Fatal(m["Risk"])
		}
		outcomes(t, m["Free"], Proven, Violated)
	})
}

func TestCallOverflow(t *testing.T) {
	const src = `package p
//proof:requires x == 2147483647
//proof:ensures r == x+1
func Width(x int)(r int){return inc(x)}
//proof:requires x == 2147483647
//proof:ensures r == x
func Arg(x int)(r int){return last(x+1)}
//proof:requires x == 2147483647
//proof:ensures r == x
func Exact(x int)(r int){return stable(x)}
//proof:ensures true
func inc(x int)(r int){return x+1}
//proof:requires n > 0
//proof:ensures r == n-1
func last(n int)(r int){return n-1}
//proof:requires n+1 > n
//proof:ensures r == n
func stable(n int)(r int){return n}
`
	callMatrix(t, map[string]string{"f.go": src}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Exact"], Proven)
		if m["Arg"].Function.IntBits == 32 {
			outcomes(t, m["Width"], Violated)
			outcomes(t, m["Arg"], Unknown)
			w := m["Width"].Goals[0].Witnesses[0]
			if w.Inputs[0].Value != concrete.Integer(math.MaxInt32) || w.Results[0].Value != concrete.Integer(math.MinInt32) {
				t.Fatal(w)
			}
		} else {
			outcomes(t, m["Width"], Proven)
			outcomes(t, m["Arg"], Proven)
		}
	})
}
