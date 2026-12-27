package verify

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
)

func TestScalarEncodings(t *testing.T) {
	requireZ3(t)
	const nested = `package p
type Label string
type Flag bool
type Node struct { Name Label; Live Flag }
type Pair struct { From, To Node; Meta struct { Note string } }
const special Label = "secret (exit)"
const same Label = "secret \x28exit)"
//proof:ensures r == (pair.From.Live && pair.From.Name == same && pair.To.Name != other.Name && pair.Meta.Note == "")
//proof:ensures !r
func Accept(pair Pair, other Node)(r Flag){
    if !pair.From.Live || (pair.From).Name != special { return false }
    return pair.To.Name != other.Name && pair.Meta.Note == ""
}
`
	const free = `package p
type Tag string
type Record struct{ A,B Tag }
//proof:requires x.A != "" && x.A != "s1" && x.B != "" && x.B != "s1" && x.A != x.B
//proof:ensures r == x.A
//proof:ensures r == x.B
func Pick(x Record)(r Tag){return (x).A}
`
	const bytes = `package p
type Key string
const invalid Key = "\xff\x00"
const replacement Key = "\ufffd\000"
//proof:requires s == "\377\x00" && t == "�\x00"
//proof:ensures s == invalid && t == replacement && s != t && "é" != "e\u0301"
//proof:ensures r == s
//proof:ensures r == t
func Choose(s,t Key)(r Key){
    if s == replacement {return s}
    return t
}
`
	const huge = `package p
type Count int
type S struct { N Count }
const large = 1 << 100
const negative = -large - 2
const step Count = 1
//proof:requires s.N == 2147483647
//proof:ensures r == s.N + step
//proof:ensures s.N + negative + large == s.N - 2 && negative < -9223372036854775808
//proof:ensures r == s.N - 1
func Inc(s S)(r Count){return s.N + step}
`
	const field = `package p
type Count int
type S struct { N Count }
//proof:requires s.N == 2147483647
//proof:ensures r.N == s.N + 1
//proof:ensures wrapped == (r.N < 0)
//proof:ensures r.N == s.N
func Inc(s S)(r S,wrapped bool){
 var n Count = s.N
 r = s
 r.N = n+1
 if r.N < 0 {wrapped=true}
 return
}
`
	const raw = "package p\n//proof:ensures r == `a  b`\n//proof:ensures r == \"a b\"\nfunc Value()(r string){return \"a  \\x62\"}"
	const impossible = `package p
const A="x"
const B="\x78"
//proof:requires v == A && v != B
//proof:ensures r
func F(v string)(r bool){return true}
`
	const bools = `package p
type Feature bool
const enabled Feature=true
//proof:ensures r == !x
//proof:ensures r == x
func F(x Feature)(r Feature){if x == enabled { return false }; return enabled}
`
	const shadow = `package p
const true=false
//proof:ensures r == true
func F()(r bool){return !false}
`
	for _, arch := range []string{"386", "amd64"} {
		sum := Proven
		if arch == "386" {
			sum = Violated
		}
		for _, tc := range []struct {
			name, src string
			want      []Status
		}{
			{"nested", nested, []Status{Proven, Violated}},
			{"free", free, []Status{Proven, Violated}},
			{"bytes", bytes, []Status{Proven, Violated, Proven}},
			{"large", huge, []Status{sum, Proven, Violated}},
			{"field", field, []Status{sum, Proven, Violated}},
			{"raw", raw, []Status{Proven, Violated}},
			{"impossible", impossible, []Status{Invalid}},
			{"bool", bools, []Status{Proven, Violated}},
			{"shadow", shadow, []Status{Violated}},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				f := load(t, arch, tc.src)
				bv := func(ctx context.Context, q proof.Query) (solver.Result, error) {
					if strings.Contains(q.Formula, "secret") || strings.Contains(q.Formula, "pair.") || strings.Contains(q.Formula, "�") {
						t.Fatalf("source text in SMT: %s", q.Formula)
					}
					return solver.Query(ctx, q.Formula, q.Variables)
				}
				for _, solve := range []proof.Solve{nil, bv} {
					r := Check(t.Context(), f, 10*time.Second, solve)
					outcomes(t, r, tc.want...)
					if len(r.Errors) != 0 {
						t.Fatal(r.Errors)
					}
					switch tc.name {
					case "free":
						w := r.Goals[1].Witnesses[0]
						a, b := w.Inputs[0].Fields[0].Value, w.Inputs[0].Fields[1].Value
						if a == b || a.Bytes == "" || b.Bytes == "" || a.Bytes == "s1" || b.Bytes == "s1" || w.Results[0].Value != a {
							t.Fatal(w)
						}
					case "nested":
						w := r.Goals[1].Witnesses[0]
						if len(w.Path.Branches) != 1 || w.Path.Branches[0].Taken || w.Results[0].Value != concrete.Boolean(true) ||
							w.Inputs[0].Fields[0].Fields[0].Value != concrete.String("secret (exit)") {
							t.Fatal(w)
						}
					case "bytes":
						w := r.Goals[1].Witnesses[0]
						if w.Results[0].Value != concrete.String("�\x00") || w.Inputs[0].Value != concrete.String("\xff\x00") {
							t.Fatal(w)
						}
					case "large":
						if arch == "386" && r.Goals[0].Witnesses[0].Results[0].Value != concrete.Integer(-1<<31) {
							t.Fatal(r)
						}
					case "field":
						w := r.Goals[2].Witnesses[0]
						want := int64(1 << 31)
						if arch == "386" {
							want = -want
						}
						if w.Results[0].Fields[0].Value != concrete.Integer(want) || w.Results[1].Value != concrete.Boolean(want < 0) {
							t.Fatal(w)
						}
					}
				}
			})
		}
	}
}

func TestStringModelReplay(t *testing.T) {
	f := load(t, "386", `package p
type P struct{ S string }
//proof:requires p.S == "a"
//proof:ensures r == "b"
func F(p P)(r string){return p.S}
`)
	// Labels 0 and 1 are "a" and "b". Label 2 is empty and 3 is fresh.
	for _, tc := range []struct {
		name    string
		in, out int64
		want    Status
	}{
		{"valid", 0, 0, Violated},
		{"different result", 0, 2, Error},
		{"fresh result", 0, 3, Error},
		{"false requires", 2, 2, Error},
		{"negative", -1, 0, Error},
		{"outside input", 4, 0, Error},
		{"outside output", 0, 4, Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
				switch q.Kind {
				case proof.Preconditions:
					return solver.Result{Status: solver.Sat}, nil
				case proof.Coverage:
					return solver.Result{Status: solver.Unsat}, nil
				}
				return solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
					"arg0": {Int: big.NewInt(tc.in)}, "out": {Int: big.NewInt(tc.out)},
				}}, nil
			}
			r := Check(t.Context(), f, time.Second, solve)
			outcomes(t, r, tc.want)
			if (len(r.Errors) > 0) != (tc.want == Error) {
				t.Fatal(r.Errors)
			}
		})
	}
}
