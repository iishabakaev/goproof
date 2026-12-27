package verify

import (
	"context"
	"math/big"
	"slices"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
)

func standalone(ctx context.Context, q proof.Query) (solver.Result, error) {
	return solver.Query(ctx, q.Formula, q.Variables)
}

// The second goal on each body distinguishes an incorrect implementation
// of the same rule, even if the first goal has already been proved.
func TestStateEncodings(t *testing.T) {
	requireZ3(t)
	for _, tc := range []struct{ name, src string }{
		{"groups", `type N int
//proof:ensures a == x && b == 0 && c == x
//proof:ensures a == b
func F(x N)(a,b,c N){
 var (z N; first,second N = x,z; old=first)
 first, _ = second, x
 a,b,c=old,first,x
 return
}`},
		{"short", `//proof:ensures a == x && b == 0
//proof:ensures a == b
func F(x int)(a,b int){x,old,_:=0,x,x; b,fresh:=x,old; return fresh,b}`},
		{"shadow", `const b=7
//proof:ensures a == x && b == 7 && c == x
//proof:ensures a == b
func F(x int)(a,b,c int){
 a=x
 {var x=7; a:=x; b=a}
 c=x; return
}`},
		{"entry", `type R struct{N int}
type V struct{R R}
//proof:requires x.R.N == 8
//proof:ensures a.R.N == x.R.N && b == 0
//proof:ensures b == x.R.N
func F(x V)(a V,b int){a=x; x.R.N=0; return a,x.R.N}`},
		{"continuation", `//proof:ensures r == (x == 0) && n == x
//proof:ensures !r
func F(x int)(n int,r bool){
 if y:=x; y<0 {return x,false} else if n=y; n==0 {n=3; r=true} else {x=0}
 if r {n=x}
 return
}`},
		{"swap", `//proof:requires x != y
//proof:ensures a == y && b == x
//proof:ensures a == x && b == y
func F(x,y int)(a,b int){x,y=y,x; a,b=y,x; return b,a}`},
		{"overlap", `type P struct{A,B int}
//proof:ensures a == 2 && b == 4 && c == 5 && d == 1
//proof:ensures a == 4 || b == 2 || c == 0 || d != 1
func F()(a,b,c,d int){
 p:=P{1,2}; q:=p
 p,p.A=P{3,4},p.B
 q.A,q=0,P{B:q.A,A:5}
 a,b,c,d=3,p.B,q.A,q.B
 a,a,d=0,p.A,d
 return
}`},
		{"literal", `type S string
type Part struct{A,B S}
type Whole struct{Key S; P Part}
//proof:ensures out.P.B == x && out.P.A == "" && out.Key == "\xff" && s == x
//proof:ensures out.P.A == x
func F(x S)(out Whole,s S){
 var _ = Part{}
 out=Whole{P: Part{B:x},Key:"\xff"}
 z:=Whole{P:out.P}.P
 s=(Whole{"a",z}).P.B
 return
}`},
		{"folded", `type R struct{B bool}
//proof:ensures r.B && ok
//proof:ensures !r.B || !ok
func F()(r R, ok bool){
 x := (2147483647+1)>0
 return R{B:(2147483647+1)>0},x
}`},
		{"readResult", `type Pair struct{X,Y int}
//proof:ensures p.X == 1 && p.Y == 0 && ok
//proof:ensures !ok
func F()(p Pair,ok bool){ p.X,ok=p.Y+1,!ok;return }`},
		{"noLeaves", `type Empty struct{}
type Box struct{E Empty}
//proof:ensures true
//proof:ensures false
func F(x Empty)(a Box,b Empty){a=Box{x}; return a,Empty{}}`},
	} {
		for _, arch := range []string{"386", "amd64"} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				f := load(t, arch, "package p\n"+tc.src)
				for _, solve := range []proof.Solve{nil, standalone} {
					got := Check(t.Context(), f, 10*time.Second, solve)
					outcomes(t, got, Proven, Violated)
					if len(got.Errors) != 0 || got.StopReason != nil {
						t.Fatal(got)
					}
					w := got.Goals[1].Witnesses[0]
					if len(w.Results) != f.Signature.Results().Len() || len(w.Inputs) != f.Signature.Params().Len() {
						t.Fatal(w)
					}
					switch tc.name {
					case "swap":
						if w.Inputs[0].Value == w.Inputs[1].Value || w.Results[0].Value != w.Inputs[1].Value || w.Results[1].Value != w.Inputs[0].Value {
							t.Fatal(w)
						}
					case "entry":
						if w.Inputs[0].Fields[0].Fields[0].Value != concrete.Integer(8) || w.Results[1].Value != concrete.Integer(0) {
							t.Fatal(w)
						}
					case "noLeaves":
						if w.Inputs[0].Fields == nil || w.Results[0].Fields[0].Fields == nil || w.Results[1].Fields == nil {
							t.Fatal(w)
						}
					}
				}
			})
		}
	}
}

func TestZeroStrings(t *testing.T) {
	requireZ3(t)
	for _, src := range []string{
		"//proof:ensures r == s\nfunc Zero(s string)(r string){return}",
		"//proof:ensures false\nfunc Empty()(r string){return}",
		`type P struct{S string}
type T struct{N int; P P}
//proof:ensures a==b || b==c || a==c || r.P.S==a || r.P.S==b || r.P.S==c
func Many(a,b,c string)(r T){var x T; x.N=1;return T{N:x.N}}`,
	} {
		f := load(t, "386", "package p\n"+src)
		for _, solve := range []proof.Solve{nil, standalone} {
			r := Check(t.Context(), f, 10*time.Second, solve)
			outcomes(t, r, Violated)
			w := r.Goals[0].Witnesses[0]
			out := w.Results[0]
			if len(w.Inputs) == 3 {
				out = out.Fields[1].Fields[0]
			}
			if out.Value != concrete.String("") {
				t.Fatal(w)
			}
			seen := map[concrete.Value]bool{out.Value: true}
			for _, in := range w.Inputs {
				if seen[in.Value] {
					t.Fatal(w)
				}
				seen[in.Value] = true
			}
		}
	}
}

func TestTupleModel(t *testing.T) {
	f := load(t, "386", `package p
type V struct{A int; B bool}
//proof:ensures r.A == 0
func F(x int)(r V, ok bool){return V{x,false},true}
`)
	want := []solver.Variable{{Name: "arg0", Width: 32}, {Name: "out0", Width: 32}, {Name: "out1"}, {Name: "out2"}}
	for _, tc := range []struct {
		name    string
		corrupt func(map[string]solver.Value)
	}{
		{"valid", nil},
		{"unused field", func(m map[string]solver.Value) { m["out1"] = solver.Value{Bool: true} }},
		{"second result", func(m map[string]solver.Value) { m["out2"] = solver.Value{} }},
		{"missing", func(m map[string]solver.Value) { delete(m, "out1") }},
		{"substituted", func(m map[string]solver.Value) { delete(m, "out1"); m["other"] = solver.Value{} }},
		{"wrong sort", func(m map[string]solver.Value) { m["out2"] = solver.Value{Int: big.NewInt(1)} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Check(t.Context(), f, time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
				switch q.Kind {
				case proof.Preconditions:
					return solver.Result{Status: solver.Sat}, nil
				case proof.Coverage:
					return solver.Result{Status: solver.Unsat}, nil
				}
				if !slices.Equal(q.Variables, want) {
					t.Fatalf("variables %+v", q.Variables)
				}
				m := map[string]solver.Value{"arg0": {Int: big.NewInt(1)}, "out0": {Int: big.NewInt(1)}, "out1": {}, "out2": {Bool: true}}
				if tc.corrupt != nil {
					tc.corrupt(m)
				}
				return solver.Result{Status: solver.Sat, Values: m}, nil
			})
			if tc.corrupt == nil {
				outcomes(t, got, Violated)
			} else {
				outcomes(t, got, Error)
				if len(got.Errors) != 1 {
					t.Fatal(got)
				}
			}
		})
	}
}
