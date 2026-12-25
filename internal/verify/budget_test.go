package verify

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

func TestBudget(t *testing.T) {
	f := load(t, "amd64", choices)
	next := load(t, "amd64", `package p
//proof:ensures r == x
func Next(x bool) (r bool) { return x }`)
	// Each query costs 1 s. The first witness takes another 0.5 s
	// immediately after query 7. No wall clock or Z3 process is involved.
	for _, tc := range []struct {
		name             string
		budget           time.Duration
		queries, replays int
		first, third     Status
	}{
		{"late unsat", 3500 * time.Millisecond, 4, 0, Unknown, Unknown},
		{"during replay", 7250 * time.Millisecond, 7, 1, Proven, Unknown},
		{"after witness", 8 * time.Second, 8, 1, Proven, Violated},
		{"late sat", 10 * time.Second, 10, 1, Proven, Violated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var shared context.Context
				delay := func(ctx context.Context, d time.Duration) {
					t.Helper()
					if shared == nil {
						shared = ctx
					}
					deadline, ok := ctx.Deadline()
					if !ok || !deadline.Equal(start.Add(tc.budget)) || ctx != shared || ctx.Err() != nil {
						t.Fatalf("unexpected context %v", ctx)
					}
					select {
					case <-ctx.Done():
					case <-time.After(d):
					}
				}
				queries, replays := 0, 0
				solve := func(ctx context.Context, q proof.Query) (solver.Result, error) {
					queries++
					delay(ctx, time.Second)
					return answers(f, q), nil // even a conclusive answer can arrive too late
				}
				replay := func(ctx context.Context, fn targets.Function, c witness.Candidate, m witness.Model) witness.Result {
					replays++
					if m != witness.Exact || fn.Decl != f.Decl || fn.Package != f.Package {
						t.Fatal("expected exact replay on the checked tree")
					}
					delay(ctx, time.Second/2)
					return witness.Check(ctx, fn, c, m)
				}
				r := check(t.Context(), f, tc.budget, solve, replay)
				if time.Since(start) != tc.budget || r.Budget != tc.budget || queries != tc.queries || replays != tc.replays ||
					!errors.Is(r.StopReason, context.DeadlineExceeded) || len(r.Errors) != 0 {
					t.Fatalf("elapsed %v, %d queries, %d replays: %+v", time.Since(start), queries, replays, r)
				}
				outcomes(t, r, tc.first, Unknown, tc.third, Unknown, Unknown)
				for _, g := range r.Goals {
					if g.Status == Unknown && !errors.Is(g.Reason, context.DeadlineExceeded) {
						t.Fatal(g)
					}
				}
				if issues := r.Goals[1].Issues; queries >= 5 && (len(issues) != 1 || issues[0].Reason.Error() != "incomplete") {
					t.Fatal("lost the earlier open path")
				}

				start = time.Now()
				fresh := func(ctx context.Context, q proof.Query) (solver.Result, error) {
					end, ok := ctx.Deadline()
					if ctx == shared || !ok || !end.Equal(start.Add(tc.budget)) {
						t.Fatal("next function did not get its own deadline")
					}
					time.Sleep(time.Second)
					if q.Kind == proof.Preconditions {
						return solver.Result{Status: solver.Sat}, nil
					}
					return solver.Result{Status: solver.Unsat}, nil
				}
				outcomes(t, Check(t.Context(), next, tc.budget, fresh), Proven)
			})
		})
	}
}

func TestStopAfterOnlyGoalSettled(t *testing.T) {
	f := load(t, "386", `package p
//proof:ensures false
func F(x bool) (r bool) {
	if x { return true }
	return false
}`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := Check(ctx, f, time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
		switch q.Kind {
		case proof.Preconditions:
			return solver.Result{Status: solver.Sat}, nil
		case proof.Coverage:
			return solver.Result{Status: solver.Unsat}, nil
		}
		if q.PathIndex == 1 {
			cancel()
		}
		return model(q.PathIndex == 0), nil
	})
	outcomes(t, r, Violated)
	if !errors.Is(r.StopReason, context.Canceled) || len(r.Goals[0].Witnesses) != 1 || len(r.Errors) != 0 {
		t.Fatal(r)
	}
}

func TestStoppedBeforeFirstQuery(t *testing.T) {
	f := load(t, "386", choices)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		parent context.Context
		budget time.Duration
		want   error
	}{
		{t.Context(), 0, context.DeadlineExceeded},
		{canceled, time.Second, context.Canceled},
	} {
		r := Check(tc.parent, f, tc.budget, func(context.Context, proof.Query) (solver.Result, error) {
			t.Fatal("unexpected solver call")
			return solver.Result{}, nil
		})
		outcomes(t, r, Unknown, Unknown, Unknown, Unknown, Unknown)
		for _, g := range r.Goals {
			if !errors.Is(g.Reason, tc.want) || len(r.Errors) != 0 {
				t.Fatal(r)
			}
		}
	}
}
