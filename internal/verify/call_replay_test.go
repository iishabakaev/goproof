package verify

import (
	"context"
	"math"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/witness"
)

func TestCallReplay(t *testing.T) {
	t.Run("386", func(t *testing.T) { checkCallReplay[int32](t, "386", math.MaxInt32) })
	t.Run("amd64", func(t *testing.T) { checkCallReplay[int64](t, "amd64", math.MaxInt64) })
}

func checkCallReplay[I int32 | int64](t *testing.T, arch string, max I) {
	const src = `package p
//proof:ensures !ok
//proof:ensures r.B == p.B
func F(p Pair)(r Pair,ok bool){
 if p.A>0 && positive(p.A) {
   positive(p.A)
   return next(p)
 }
 return p,false
}
`
	const helpers = `package p
type Pair struct{A,B int}
//proof:requires x > 0
//proof:ensures ok
func positive(x int)(ok bool){return x>0}
//proof:ensures true
func next(p Pair)(r Pair,ok bool){
 p.A=p.A+1
 if p.A<=0 {return p,false}
 return p,true
}
`
	fs := loadPackage(t, arch, map[string]string{"a.go": src, "z.go": helpers}).Functions
	f := fs[0]
	type pair struct{ a, b I }
	next := func(p pair) (pair, bool) {
		p.a = p.a + 1
		if p.a <= 0 {
			return p, false
		}
		return p, true
	}
	positive := func(x I) bool { return x > 0 }
	trusted := func(p pair) (pair, bool) {
		if p.a > 0 && positive(p.a) {
			positive(p.a)
			return next(p)
		}
		return p, false
	}
	for _, x := range []I{-max - 1, -1, 0, 1, max} {
		p := pair{x, max}
		r, ok := trusted(p)
		got, err := concrete.Evaluate(t.Context(), f, []concrete.Value{concrete.Integer(int64(x)), concrete.Integer(int64(max))})
		want := []concrete.Value{concrete.Integer(int64(r.a)), concrete.Integer(int64(r.b)), concrete.Boolean(ok)}
		if err != nil || !slices.Equal(got.Results, want) || !slices.Equal(got.Ensures, []bool{!ok, true}) ||
			len(got.Path) != 1 || got.Path[0].Taken != (x > 0) {
			t.Fatalf("%v: %+v %v, want %v", p, got, err, want)
		}
	}

	var exits []paths.Path
	if err := paths.Walk(t.Context(), f, func(p paths.Path) error { exits = append(exits, p); return nil }); err != nil || len(exits) != 2 {
		t.Fatal(err, exits)
	}
	n := concrete.Integer
	base := witness.Candidate{Goal: f.Goals[0].Key, Path: exits[0], Inputs: []concrete.Value{n(1), n(3)}, Results: []concrete.Value{n(2), n(3), concrete.Boolean(true)}}
	valid := witness.Check(t.Context(), f, base, witness.Exact)
	if valid.Status != witness.Violated || len(valid.Witness.Path.Steps) != 2 || valid.Witness.ReturnPos.Line != 7 || valid.Witness.ConditionPos.Line != 2 {
		t.Fatal(valid)
	}
	for name, mutate := range map[string]func(*witness.Candidate){
		"path":        func(c *witness.Candidate) { c.Path = exits[1] },
		"return":      func(c *witness.Candidate) { c.Path.Return = exits[1].Return },
		"steps":       func(c *witness.Candidate) { c.Path.Steps = c.Path.Steps[:1] },
		"goal":        func(c *witness.Candidate) { c.Goal = f.Goals[1].Key },
		"other field": func(c *witness.Candidate) { c.Results[1] = n(4) },
		"extra":       func(c *witness.Candidate) { c.Results = append(c.Results, n(0)) },
		"result":      func(c *witness.Candidate) { c.Results[2] = concrete.Boolean(false) },
	} {
		c := base
		c.Results = slices.Clone(c.Results)
		mutate(&c)
		for model, want := range map[witness.Model]witness.Status{witness.Exact: witness.Error, witness.Approximate: witness.Unknown} {
			if r := witness.Check(t.Context(), f, c, model); r.Status != want || r.Witness != nil {
				t.Fatalf("%s: %+v", name, r)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r := witness.Check(ctx, f, base, witness.Exact); r.Status != witness.Unknown || r.Witness != nil {
		t.Fatal(r)
	}

	// The solver lies only about B, a leaf absent from the queried goal.
	got := CheckAll(t.Context(), fs, time.Second, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		if q.Kind == proof.Violation && q.Goal == base.Goal && q.PathIndex == 0 {
			return solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
				"arg0": {Int: big.NewInt(1)}, "arg1": {Int: big.NewInt(3)},
				"out0": {Int: big.NewInt(2)}, "out1": {Int: big.NewInt(4)}, "out2": {Bool: true},
			}}, nil
		}
		return success(ctx, q)
	})
	outcomes(t, got[0], Error, Proven)
	if len(got[0].Errors) != 1 || !strings.Contains(got[0].Errors[0].Error(), "claimed results") {
		t.Fatal(got[0])
	}

	// Replay checks actual callee contracts even if upstream data is corrupt.
	for _, tc := range []struct{ name, code, helper string }{
		{"requires", strings.Replace(src, "p.A>0 && ", "", 1), helpers},
		{"ensures", src, strings.Replace(helpers, "ensures ok", "ensures !ok", 1)},
	} {
		g := loadPackage(t, arch, map[string]string{"a.go": tc.code, "z.go": tc.helper}).Functions[0]
		x := int64(1)
		if tc.name == "requires" {
			x = 0
		}
		if _, err := concrete.Evaluate(t.Context(), g, []concrete.Value{n(x), n(3)}); err == nil || !strings.Contains(err.Error(), "false "+tc.name) {
			t.Fatal(tc.name, err)
		}
	}
}
