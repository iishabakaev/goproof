package verify

import (
	"context"
	"errors"
	"go/ast"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

func requireZ3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); err != nil {
		if !errors.Is(err, exec.ErrNotFound) {
			t.Fatal(err)
		}
		t.Skipf("requires real Z3: %v", err)
	}
}

func TestZ3Allocate(t *testing.T) {
	requireZ3(t)
	src, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	// Fix the inputs without moving the directives or return statements.
	broken := strings.NewReplacer(
		"requires used >= 0", "requires used == 8",
		"requires limit >= used", "requires limit == 10",
		"requires amount >= 0", "requires amount == 5",
		"return used\n", "return used + amount\n",
	).Replace(string(src))
	for arch, bits := range map[string]int{"386": 32, "amd64": 64} {
		t.Run(arch, func(t *testing.T) {
			const budget = 10 * time.Second
			f := load(t, arch, string(src))
			r := Check(t.Context(), f, budget, nil)
			outcomes(t, r, Proven, Proven, Proven, Proven)
			if len(r.Errors) != 0 || r.Version == "" || !slices.Equal(r.Parameters, []string{"-in", "-smt2"}) ||
				r.Budget != budget || r.Function.IntBits != bits || r.Function.Decl != f.Decl || !slices.Equal(r.Function.Requires, f.Requires) {
				t.Fatal(r)
			}

			f = load(t, arch, broken)
			r = Check(t.Context(), f, budget, nil)
			outcomes(t, r, Violated, Proven, Proven, Violated)
			w := r.Goals[0].Witnesses[0]
			stmt := f.Decl.Body.List[0].(*ast.IfStmt)
			want := []witness.Input{
				{Name: "used", Value: concrete.Integer(8)},
				{Name: "limit", Value: concrete.Integer(10)},
				{Name: "amount", Value: concrete.Integer(5)},
			}
			if len(r.Errors) != 0 || w.Goal.Function != "Allocate" || w.Condition != "result <= limit" ||
				w.ConditionPos.Line != 8 || w.ConditionPos.Column != 1 || w.ReturnPos.Line != 14 || w.ReturnPos.Column != 3 ||
				w.ReturnPos.Filename != f.Package.Files[0].Name || w.ConditionPos.Filename != w.ReturnPos.Filename ||
				!reflect.DeepEqual(w.Inputs, want) || w.Results[0].Value != concrete.Integer(13) || w.Path.Return != stmt.Body.List[0] ||
				!slices.Equal(w.Path.Branches, []paths.Branch{{Cond: stmt.Cond, Taken: true}}) {
				t.Fatal(w)
			}
		})
	}
}

func TestZ3CheckAll(t *testing.T) {
	requireZ3(t)
	const budget = 10 * time.Second
	negate := load(t, "amd64", `package p
//proof:ensures r == -x
//proof:ensures r >= -9223372036854775808
func Negate(x int) (r int) { return -x }
`)
	impossible := load(t, "386", `package p
//proof:requires x > 2147483647
//proof:ensures r == x
func Identity(x int) (r int) { return x }
`)
	// Exercise more functions than slots, sharing read-only inputs. Skipped
	// declarations must leave no holes in the ordered results.
	group := []targets.Function{negate, {Status: targets.Skipped}, impossible}
	functions := slices.Repeat(group, 5)
	got := CheckAll(t.Context(), functions, budget, nil)
	if len(got) != 10 {
		t.Fatalf("got %d results", len(got))
	}
	for i, r := range got {
		if len(r.Errors) != 0 || r.Budget != budget {
			t.Fatal(r)
		}
		if i%2 == 1 {
			outcomes(t, r, Invalid)
			continue
		}
		outcomes(t, r, Violated, Proven)
		w := r.Goals[0].Witnesses[0]
		minInt := concrete.Integer(-1 << 63)
		if w.Inputs[0].Value != minInt || w.Results[0].Value != minInt {
			t.Fatal(w)
		}
	}
}

func TestZ3ProofCache(t *testing.T) {
	requireZ3(t)
	const budget = 10 * time.Second
	const src = `package p
//proof:requires x == 2147483647
//proof:ensures r == x+1
func Inc(x int) (r int) { return x+1 }
`
	var cache Cache
	wide := load(t, "amd64", src)
	renamed := load(t, "amd64", "\n"+strings.Replace(src, "func Inc", "func Next", 1))
	narrow := load(t, "386", src)
	batch := []targets.Function{wide, renamed}
	got := cache.CheckAll(t.Context(), batch, budget, nil)
	outcomes(t, got[0], Proven)
	outcomes(t, got[1], Proven)
	if got[1].Function.Decl != renamed.Decl || got[1].Goals[0].Key != renamed.Goals[0].Key ||
		got[1].Version == "" || got[1].Version != got[0].Version {
		t.Fatal(got)
	}
	got[0].Parameters[0] = "changed"
	got[0].Goals[0].Status = Unknown
	got = cache.CheckAll(t.Context(), []targets.Function{wide, narrow}, budget, nil)
	outcomes(t, got[0], Proven)
	outcomes(t, got[1], Violated)
	if got[0].Parameters[0] != "-in" || got[1].Goals[0].Witnesses[0].Results[0].Value != concrete.Integer(-1<<31) {
		t.Fatal(got)
	}

	// No cached proof can override cancellation, a zero budget, or a
	// caller-provided solver, even for the same declaration.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, results := range [][]Result{
		cache.CheckAll(ctx, batch, budget, nil),
		cache.CheckAll(t.Context(), batch, 0, nil),
	} {
		for _, r := range results {
			outcomes(t, r, Unknown)
			if r.StopReason == nil {
				t.Fatal(r)
			}
		}
	}
	calls := 0
	got = cache.CheckAll(t.Context(), batch, budget, func(context.Context, proof.Query) (solver.Result, error) {
		calls++
		return solver.Result{Status: solver.Unknown, Reason: "limit"}, nil
	})
	for _, r := range got {
		outcomes(t, r, Unknown)
	}
	if calls != len(batch) {
		t.Fatalf("got %d calls for %d functions", calls, len(batch))
	}
}

func TestZ3PartialResults(t *testing.T) {
	requireZ3(t)
	// With just two complementary guards Z3 can simplify coverage even
	// under the resource limit. Use three paths to exercise the limit.
	f := load(t, "386", `package step
//proof:requires x >= 0
//proof:requires x <= 3
//proof:ensures r <= x
//proof:ensures r >= 0
//proof:ensures r <= 2
//proof:ensures r >= x
func Step(x int) (r int) {
	if x == 0 { return 1 }
	if x < 0 { return -1 }
	return x - 1
}`)
	const budget = 10 * time.Second
	const limit = "(set-option :rlimit 1)\n"
	for _, kind := range []proof.Kind{proof.Preconditions, proof.Coverage} {
		r := Check(t.Context(), f, budget, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			if q.Kind == kind {
				q.Formula = limit + q.Formula
			}
			return solver.Query(ctx, q.Formula, q.Variables)
		})
		outcomes(t, r, Unknown, Unknown, Unknown, Unknown)
		if len(r.Errors) != 0 || !strings.Contains(r.Goals[0].Reason.Error(), string(kind)) {
			t.Fatal(r)
		}
	}

	// Force unknown on one path of both a false and a true promise.
	// Corrupt the model of the last promise before replay.
	r := Check(t.Context(), f, budget, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		if (q.Goal == f.Goals[0].Key || q.Goal == f.Goals[2].Key) && q.PathIndex == 1 {
			q.Formula = limit + q.Formula
		}
		a, err := solver.Query(ctx, q.Formula, q.Variables)
		if q.Goal == f.Goals[3].Key && a.Status == solver.Sat {
			a.Values["out"] = a.Values["arg0"] // the actual result is x - 1
		}
		return a, err
	})
	outcomes(t, r, Violated, Proven, Unknown, Error)
	if len(r.Goals[0].Issues) != 1 || len(r.Goals[2].Issues) != 1 ||
		len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Error(), "claimed result") {
		t.Fatal(r)
	}
}
