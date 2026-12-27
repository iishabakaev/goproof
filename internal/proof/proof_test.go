package proof

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/formula"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
)

func load(t *testing.T, arch, src string) targets.Function {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"go.mod": "module example.org\ngo 1.26.0\n", "f.go": src} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOFLAGS=", "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off")}
	r := targets.Collect(loader.Load(t.Context(), cfg, "."))
	if r.Incomplete() || len(r.Functions) != 1 || r.Functions[0].Status != targets.Ready {
		t.Fatalf("expected one ready function: %+v", r)
	}
	return r.Functions[0]
}

const branches = `package p
//proof:requires a
//proof:requires !b
//proof:ensures true
//proof:ensures false
//proof:ensures r
//proof:ensures !r
func F(a, b, c bool) (r bool) {
	if b { return !a }
	if c { return b }
	return a
}
`

func TestPrerequisites(t *testing.T) {
	f := load(t, "amd64", branches)
	for _, tc := range []struct {
		name   string
		kind   Kind
		answer solver.Status
		want   Status
	}{
		{"contradiction", Preconditions, solver.Unsat, Invalid},
		{"unknown inputs", Preconditions, solver.Unknown, Unknown},
		{"missing path", Coverage, solver.Sat, Error},
		{"unknown coverage", Coverage, solver.Unknown, Unknown},
		{"protocol error", Preconditions, solver.Error, Error},
		{"empty status", Coverage, "", Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []Kind
			solve := func(ctx context.Context, q Query) (solver.Result, error) {
				calls = append(calls, q.Kind)
				if q.Kind == tc.kind {
					return solver.Result{Status: tc.answer, Reason: "incomplete"}, nil
				}
				return solver.Result{Status: solver.Sat}, nil
			}
			r := Check(t.Context(), f, solve, func(p Pair) { t.Fatalf("unexpected pair %+v", p) })
			want := []Kind{Preconditions}
			if tc.kind == Coverage {
				want = append(want, Coverage)
			}
			if !slices.Equal(calls, want) || r.Status != tc.want || r.Reason == nil {
				t.Fatalf("calls %v, result %+v", calls, r)
			}
			if tc.want == Unknown && !strings.Contains(r.Reason.Error(), "incomplete") {
				t.Fatal(r.Reason)
			}
		})
	}
}

func TestPathLimitBeforeEncoding(t *testing.T) {
	f := load(t, "amd64", branches)
	e, err := formula.New(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		walk := func(ctx context.Context, f targets.Function, visit func(paths.Path) error) error {
			return paths.Walk(ctx, f, func(p paths.Path) error {
				for range 128 {
					if err := visit(p); err != nil {
						t.Fatal(err)
					}
				}
				if canceled {
					cancel()
				}
				// Neither the guard nor the return may be encoded on attempt 129.
				return visit(paths.Path{Branches: []paths.Branch{{}}})
			})
		}
		exits, covered, err := encodePaths(ctx, f, e, walk)
		cancel()
		if exits != nil || covered != "" {
			t.Fatal("returned partial paths or coverage")
		}
		if canceled {
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		} else {
			var limit *PathLimitError
			if !errors.As(err, &limit) || limit.Limit != 128 || limit.Attempted != 129 {
				t.Fatal(err)
			}
		}
	}
}

func TestIncompleteWalk(t *testing.T) {
	f := load(t, "amd64", branches)
	failure := errors.New("walk failed")
	for _, tc := range []struct {
		name string
		err  error
		want Status
	}{
		{"no exits", nil, Error},
		{"error after visits", failure, Error},
		{"deadline after visits", context.DeadlineExceeded, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			solve := func(_ context.Context, q Query) (solver.Result, error) {
				calls++
				if q.Kind != Preconditions {
					t.Fatalf("query after incomplete walk: %v", q.Kind)
				}
				return solver.Result{Status: solver.Sat}, nil
			}
			walk := func(ctx context.Context, f targets.Function, visit func(paths.Path) error) error {
				if calls != 1 || ctx != t.Context() {
					t.Fatal("expected caller context and satisfiable preconditions before walk")
				}
				if tc.err != nil {
					// Even seeing all exits cannot excuse a traversal error.
					if err := paths.Walk(ctx, f, visit); err != nil {
						t.Fatal(err)
					}
				}
				return tc.err
			}
			r := check(t.Context(), f, solve, func(Pair) { t.Fatal("unexpected pair") }, walk)
			if r.Status != tc.want || r.Reason == nil || tc.err != nil && !errors.Is(r.Reason, tc.err) {
				t.Fatal(r)
			}
		})
	}
}

// The first return is unreachable. The two reachable ones have opposite
// results. Rows are ensures in source order, columns are paths in walk order.
var branchStatuses = []PairStatus{
	Closed, Closed, Closed,
	Closed, Candidate, Candidate,
	Closed, Candidate, Closed,
	Closed, Closed, Candidate,
}

func checkBranches(t *testing.T, f targets.Function, pairs []Pair, want []PairStatus) {
	t.Helper()
	if len(pairs) != len(want) {
		t.Fatalf("got %d pairs, want %d", len(pairs), len(want))
	}
	list := f.Decl.Body.List
	b, c := list[0].(*ast.IfStmt), list[1].(*ast.IfStmt)
	returns := []ast.Stmt{b.Body.List[0], c.Body.List[0], list[2]}
	edges := [][]paths.Branch{
		{{Cond: b.Cond, Taken: true}},
		{{Cond: b.Cond}, {Cond: c.Cond, Taken: true}},
		{{Cond: b.Cond}, {Cond: c.Cond}},
	}
	for i, p := range pairs {
		k := i % 3
		if p.Status != want[i] || p.PathCount != 3 || p.PathIndex != k || p.Goal != f.Goals[i/3].Key ||
			p.Path.Return != returns[k] || !slices.Equal(p.Path.Branches, edges[k]) {
			t.Fatalf("pair %d: %+v, want %v on path %d", i, p, want[i], k)
		}
		reason := ""
		if want[i] == Open {
			reason = "incomplete"
		}
		if p.Reason != reason || (p.Status == Candidate) != (p.Candidate != nil) {
			t.Fatalf("pair %d: %+v", i, p)
		}
		if m := p.Candidate; m != nil {
			yes, no := concrete.Boolean(true), concrete.Boolean(false)
			if m.Goal != p.Goal || m.Path.Return != returns[k] || !slices.Equal(m.Path.Branches, edges[k]) ||
				!slices.Equal(m.Inputs, []concrete.Value{yes, no, concrete.Boolean(k == 1)}) || m.Results[0] != concrete.Boolean(k == 2) {
				t.Fatalf("candidate %d: %+v", i, m)
			}
		}
	}
}

func TestQueries(t *testing.T) {
	f := load(t, "amd64", branches)
	const base = "(declare-const arg0 Bool)\n(declare-const arg1 Bool)\n(declare-const arg2 Bool)\n(assert (and arg0 (not arg1)))\n"
	guards := []string{"arg1", "(and (not arg1) arg2)", "(and (not arg1) (not arg2))"}
	returns := []string{"(not arg0)", "arg1", "arg0"}
	goals := []string{"true", "false", "out", "(not out)"}
	vars := []solver.Variable{{Name: "arg0"}, {Name: "arg1"}, {Name: "arg2"}, {Name: "out"}}
	want := slices.Clone(branchStatuses)
	want[10] = Open // the last goal still has a candidate on the next path
	var pairs []Pair
	calls := 0
	solve := func(ctx context.Context, q Query) (solver.Result, error) {
		if ctx != t.Context() {
			t.Fatal("context changed")
		}
		calls++
		switch calls {
		case 1:
			if q.Kind != Preconditions || q.Formula != base || len(q.Variables) != 0 {
				t.Fatal(q)
			}
			return solver.Result{Status: solver.Sat}, nil
		case 2:
			if q.Kind != Coverage || q.Formula != base+"(assert (not (or "+strings.Join(guards, " ")+")))\n" || len(q.Variables) != 0 {
				t.Fatal(q)
			}
			return solver.Result{Status: solver.Unsat}, nil
		}
		i := calls - 3
		if i >= len(want) || len(pairs) != i {
			t.Fatalf("query %d after %d pairs", i, len(pairs))
		}
		j, k := i/3, i%3
		script := base + fmt.Sprintf("(declare-const out Bool)\n(assert (= out %s))\n(assert %s)\n(assert (not %s))\n", returns[k], guards[k], goals[j])
		if q.Kind != Violation || q.Goal != f.Goals[j].Key || q.PathIndex != k || !slices.Equal(q.Variables, vars) || q.Formula != script {
			t.Fatalf("query %d: %+v, want\n%s", i, q, script)
		}
		switch want[i] {
		case Open:
			return solver.Result{Status: solver.Unknown, Reason: "incomplete"}, nil
		case Candidate:
			return solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
				"arg0": {Bool: true}, "arg1": {}, "arg2": {Bool: k == 1}, "out": {Bool: k == 2},
			}}, nil
		default:
			return solver.Result{Status: solver.Unsat}, nil
		}
	}
	r := Check(t.Context(), f, solve, func(p Pair) { pairs = append(pairs, p) })
	if r.Status != Complete || r.Reason != nil || calls != 2+len(want) {
		t.Fatal(calls, r)
	}
	checkBranches(t, f, pairs, want)
}

func TestStop(t *testing.T) {
	f := load(t, "amd64", branches)
	expired, stop := context.WithDeadline(t.Context(), time.Time{})
	defer stop()
	r := Check(expired, f, func(context.Context, Query) (solver.Result, error) {
		t.Fatal("queried after timeout")
		return solver.Result{}, nil
	}, func(Pair) { t.Fatal("published after timeout") })
	if r.Status != Unknown || !errors.Is(r.Reason, context.DeadlineExceeded) {
		t.Fatal(r)
	}

	failure := errors.New("solver failed")
	for _, tc := range []struct {
		name   string
		want   Status
		reason error
	}{
		{"cancel during query", Unknown, context.Canceled},
		{"solver error", Error, failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var pairs []Pair
			solve := func(got context.Context, q Query) (solver.Result, error) {
				if got != ctx {
					t.Fatal("lost caller context")
				}
				a := solver.Result{Status: solver.Unsat, Version: "test", Parameters: []string{"-in"}}
				if q.Kind == Preconditions {
					a.Status = solver.Sat
				}
				if q.Kind == Violation && q.Goal == f.Goals[2].Key {
					if len(pairs) != 6 || q.PathIndex != 0 {
						t.Fatalf("expected two complete rows, got %+v", pairs)
					}
					if tc.reason == failure {
						return solver.Result{Status: solver.Error}, failure
					}
					cancel() // a late unsat must not close another pair
				}
				if q.Kind == Violation && q.Goal == f.Goals[1].Key && q.PathIndex != 0 {
					a.Status = solver.Sat
					a.Values = map[string]solver.Value{
						"arg0": {Bool: true}, "arg1": {}, "arg2": {Bool: q.PathIndex == 1}, "out": {Bool: q.PathIndex == 2},
					}
				}
				return a, nil
			}
			r := Check(ctx, f, solve, func(p Pair) { pairs = append(pairs, p) })
			if r.Status != tc.want || !errors.Is(r.Reason, tc.reason) || r.Version != "test" || !slices.Equal(r.Parameters, []string{"-in"}) {
				t.Fatal(r)
			}
			checkBranches(t, f, pairs, branchStatuses[:6])
		})
	}
}

func TestStopBetweenGoals(t *testing.T) {
	f := load(t, "amd64", branches)
	broken := slices.Clone(f.Goals)
	broken[1].Checked = nil
	for _, tc := range []struct {
		name         string
		goals        []targets.Condition
		want         Status
		calls, count int
	}{
		{"no goals", nil, Error, 0, 0},
		{"invalid second goal", broken, Error, 5, 3},
		{"canceled in visitor", f.Goals, Unknown, 5, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			fn := f
			fn.Goals = tc.goals
			calls := 0
			solve := func(_ context.Context, q Query) (solver.Result, error) {
				calls++
				if q.Kind == Preconditions {
					return solver.Result{Status: solver.Sat}, nil
				}
				return solver.Result{Status: solver.Unsat}, nil
			}
			var pairs []Pair
			r := Check(ctx, fn, solve, func(p Pair) {
				pairs = append(pairs, p)
				if tc.want == Unknown && len(pairs) == tc.count {
					cancel()
				}
			})
			if r.Status != tc.want || r.Reason == nil || calls != tc.calls {
				t.Fatal(calls, r)
			}
			checkBranches(t, f, pairs, branchStatuses[:tc.count])
		})
	}
}

func TestModel(t *testing.T) {
	f := load(t, "386", `package p
//proof:ensures r == x
func F(x int)(r int){ return x }
`)
	n := solver.Value{Int: big.NewInt(-1)}
	for name, model := range map[string]map[string]solver.Value{
		"missing":                 {"arg0": n},
		"foreign":                 {"arg0": n, "other": n},
		"wrong sort":              {"arg0": {}, "out": n},
		"outside int32":           {"arg0": n, "out": {Int: big.NewInt(math.MaxInt32 + 1)}},
		"outside int64":           {"arg0": {Int: new(big.Int).Lsh(big.NewInt(1), 64)}, "out": n},
		"wrong result for replay": {"arg0": n, "out": {Int: big.NewInt(9)}},
	} {
		t.Run(name, func(t *testing.T) {
			solve := func(_ context.Context, q Query) (solver.Result, error) {
				switch q.Kind {
				case Preconditions:
					return solver.Result{Status: solver.Sat}, nil
				case Coverage:
					return solver.Result{Status: solver.Unsat}, nil
				}
				if !slices.Equal(q.Variables, []solver.Variable{{Name: "arg0", Width: 32}, {Name: "out", Width: 32}}) {
					t.Fatal(q)
				}
				return solver.Result{Status: solver.Sat, Values: model}, nil
			}
			var pairs []Pair
			r := Check(t.Context(), f, solve, func(p Pair) { pairs = append(pairs, p) })
			if name == "wrong result for replay" {
				if r.Status != Complete || len(pairs) != 1 || pairs[0].Status != Candidate || pairs[0].Candidate.Results[0] != concrete.Integer(9) {
					t.Fatal(r, pairs)
				}
			} else if r.Status != Error || r.Reason == nil || len(pairs) != 0 {
				t.Fatal(r, pairs)
			}
		})
	}
}

func TestSolverMetadata(t *testing.T) {
	f := load(t, "amd64", branches)
	for _, tc := range []struct {
		name, first, next string
		err               error
		want              Status
	}{
		{"stable", "custom", "custom", nil, Complete},
		{"absent", "", "", nil, Complete},
		{"changed", "5.4.1", "5.5.0", nil, Error},
		{"lost", "custom", "", nil, Error},
		{"appeared", "", "custom", nil, Error},
		{"timeout", "custom", "", context.DeadlineExceeded, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, pairs := 0, 0
			solve := func(_ context.Context, q Query) (solver.Result, error) {
				calls++
				if q.Kind == Preconditions {
					return solver.Result{Status: solver.Sat, Version: tc.first}, nil
				}
				if tc.err != nil {
					return solver.Result{}, tc.err
				}
				return solver.Result{Status: solver.Unsat, Version: tc.next}, nil
			}
			r := Check(t.Context(), f, solve, func(Pair) { pairs++ })
			wantPairs := 0
			if tc.want == Complete {
				wantPairs = 12
			}
			if r.Status != tc.want || calls != 2+wantPairs || pairs != wantPairs || r.Version != tc.first {
				t.Fatalf("calls %d, pairs %d, result %+v", calls, pairs, r)
			}
			if tc.want == Error {
				for _, part := range []string{"coverage", fmt.Sprintf("expected version %q", tc.first), fmt.Sprintf("got version %q", tc.next)} {
					if !strings.Contains(r.Reason.Error(), part) {
						t.Fatal(r.Reason)
					}
				}
			} else if !errors.Is(r.Reason, tc.err) {
				t.Fatal(r.Reason)
			}
		})
	}
}
