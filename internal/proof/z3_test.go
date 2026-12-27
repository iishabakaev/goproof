package proof

import (
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
)

func z3Context(t *testing.T) context.Context {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		if !errors.Is(err, exec.ErrNotFound) {
			t.Fatal(err)
		}
		t.Skipf("requires real Z3: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func runZ3(t *testing.T, f targets.Function, want Status) []Pair {
	t.Helper()
	var pairs []Pair
	r := Check(z3Context(t), f, nil, func(p Pair) { pairs = append(pairs, p) })
	if r.Status != want || (r.Reason == nil) != (want == Complete) || r.Version == "" || !slices.Equal(r.Parameters, []string{"-in", "-smt2"}) {
		t.Fatalf("Z3 %+v, want %s", r, want)
	}
	return pairs
}

func TestZ3Branches(t *testing.T) {
	f := load(t, "amd64", branches)
	checkBranches(t, f, runZ3(t, f, Complete), branchStatuses)
}

func TestZ3Preconditions(t *testing.T) {
	const src = `package p
//proof:requires x >= 0
//proof:requires x < 0
//proof:ensures r >= 0
func F(x int)(r int) {
	if x < 0 { return -1 }
	return x
}
`
	if pairs := runZ3(t, load(t, "386", src), Invalid); len(pairs) != 0 {
		t.Fatal(pairs)
	}
	nonnegative := strings.Replace(src, "//proof:requires x < 0\n", "", 1)
	pairs := runZ3(t, load(t, "386", nonnegative), Complete)
	if len(pairs) != 2 || pairs[0].Status != Closed || pairs[1].Status != Closed {
		t.Fatal(pairs)
	}
	all := strings.Replace(nonnegative, "//proof:requires x >= 0\n", "", 1)
	pairs = runZ3(t, load(t, "386", all), Complete)
	if len(pairs) != 2 || pairs[0].Status != Candidate || pairs[1].Status != Closed {
		t.Fatal(pairs)
	}
	if c := pairs[0].Candidate; c.Inputs[0].Int >= 0 || c.Results[0] != concrete.Integer(-1) {
		t.Fatal(c)
	}
}

func TestZ3Allocate(t *testing.T) {
	source, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			f := load(t, arch, string(source))
			pairs := runZ3(t, f, Complete)
			if len(pairs) != 8 {
				t.Fatalf("got %d pairs", len(pairs))
			}
			for i, p := range pairs {
				pos := f.Package.FileSet.PositionFor(p.Path.Return.Pos(), false)
				if p.Goal != f.Goals[i/2].Key || p.PathIndex != i%2 || p.PathCount != 2 ||
					p.Status != Closed || pos.Line != []int{14, 17}[i%2] {
					t.Fatalf("pair %d at %v: %+v", i, pos, p)
				}
			}

			// Lose the reachable second path silently. A nil traversal error
			// is not sufficient: the coverage query must find the gap.
			firstOnly := func(ctx context.Context, f targets.Function, visit func(paths.Path) error) error {
				return paths.Walk(ctx, f, func(p paths.Path) error {
					if !p.Branches[0].Taken {
						return nil
					}
					return visit(p)
				})
			}
			var calls []Kind
			solve := func(ctx context.Context, q Query) (solver.Result, error) {
				calls = append(calls, q.Kind)
				a, err := solver.Query(ctx, q.Formula, q.Variables)
				if err != nil || a.Status != solver.Sat {
					t.Fatalf("%s: %+v %v\n%s", q.Kind, a, err, q.Formula)
				}
				return a, nil
			}
			r := check(z3Context(t), f, solve, func(Pair) { t.Fatal("pair after lost path") }, firstOnly)
			if !slices.Equal(calls, []Kind{Preconditions, Coverage}) || r.Status != Error || r.Reason == nil {
				t.Fatal(calls, r)
			}
		})
	}
}

func TestZ3Overflow(t *testing.T) {
	for arch, max := range map[string]int64{"386": math.MaxInt32, "amd64": math.MaxInt64} {
		t.Run(arch, func(t *testing.T) {
			f := load(t, arch, `package p
//proof:requires ok
//proof:ensures r == x + 1
func F(ok bool, x int)(r int){ return x+1 }
`)
			pairs := runZ3(t, f, Complete)
			if len(pairs) != 1 || pairs[0].Status != Candidate || pairs[0].PathCount != 1 {
				t.Fatal(pairs)
			}
			c := pairs[0].Candidate
			if c.Goal != f.Goals[0].Key || c.Path.Return != f.Decl.Body.List[0] || len(c.Path.Branches) != 0 ||
				!slices.Equal(c.Inputs, []concrete.Value{concrete.Boolean(true), concrete.Integer(max)}) || c.Results[0] != concrete.Integer(-max-1) {
				t.Fatal(c)
			}
		})
	}
}

// Both histories reach the same final return. Drop just the x && !y
// history, leaving that return and the early return in the traversal.
func TestZ3ContinuationGap(t *testing.T) {
	const src = `package p
//proof:ensures r == x
func F(x,y bool)(r bool){
 if x { if y { return true } }
 return x
}`
	omit := func(ctx context.Context, f targets.Function, visit func(paths.Path) error) error {
		return paths.Walk(ctx, f, func(p paths.Path) error {
			if len(p.Branches) == 2 && !p.Branches[1].Taken {
				return nil
			}
			return visit(p)
		})
	}
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			f := load(t, arch, src)
			var calls []Kind
			solve := func(ctx context.Context, q Query) (solver.Result, error) {
				calls = append(calls, q.Kind)
				return solver.Query(ctx, q.Formula, q.Variables)
			}
			r := check(z3Context(t), f, solve, func(Pair) { t.Fatal("checked a goal with incomplete coverage") }, omit)
			if r.Status != Error || r.Reason == nil || r.Reason.Error() != "proof: return paths do not cover preconditions" || !slices.Equal(calls, []Kind{Preconditions, Coverage}) {
				t.Fatal(calls, r)
			}
		})
	}
}
