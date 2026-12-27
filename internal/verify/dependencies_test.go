package verify

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
)

const dependency = `package p
//proof:ensures r == 1
func Root()(r int){return mid(1)}
//proof:requires x > 0
//proof:ensures r == x
func mid(x int)(r int){return leaf(x)}
//proof:requires n > 0
//proof:ensures true
//proof:ensures r == n
func leaf(n int)(r int){return n}
`

func success(_ context.Context, q proof.Query) (solver.Result, error) {
	// No version metadata, as allowed for an injected solver.
	if q.Kind == proof.Preconditions {
		return solver.Result{Status: solver.Sat}, nil
	}
	return solver.Result{Status: solver.Unsat}, nil
}

func TestCallDependencies(t *testing.T) {
	fs := loadPackage(t, "386", map[string]string{"p.go": dependency}).Functions
	ctx := t.Context()
	const budget = time.Second
	never := func(context.Context, proof.Query) (solver.Result, error) {
		t.Fatal("unproved call reached solver")
		return solver.Result{}, nil
	}
	outcomes(t, Check(ctx, fs[0], budget, never), Unknown)
	if r := proof.Check(ctx, fs[0], never, func(proof.Pair) { t.Fatal("unexpected pair") }); r.Status != proof.Unknown || r.Reason == nil {
		t.Fatal(r)
	}
	// A complete traversal with an open goal, a proof of a different
	// declaration and a truncated contract must not authorize the call.
	other := load(t, "386", "package p\n//proof:ensures true\nfunc G()(r int){return 1}")
	partial := fs[2]
	partial.Goals = partial.Goals[:1]
	for _, target := range []targets.Function{fs[2], other, partial} {
		p := proof.Check(ctx, target, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			if q.Goal == fs[2].Goals[1].Key {
				return solver.Result{Status: solver.Unknown}, nil
			}
			return success(ctx, q)
		}, func(proof.Pair) {})
		if p.Status != proof.Complete {
			t.Fatal(p)
		}
		deps := proof.Dependencies(func(*targets.Function) (proof.Evidence, string) { return p.Evidence, "" })
		if got := deps.Check(ctx, fs[1], never, func(proof.Pair) { t.Fatal("unexpected pair") }); got.Status != proof.Unknown {
			t.Fatal(got)
		}
	}
	for _, batch := range [][]targets.Function{fs[:1], fs[:2], {fs[0], fs[1], fs[1]}} {
		for _, r := range CheckAll(ctx, batch, budget, never) {
			outcomes(t, r, Unknown)
		}
	}
	for _, mutate := range []func(*targets.Function){
		func(f *targets.Function) { f.Goals = f.Goals[:1] },
		func(f *targets.Function) { f.Requires = nil },
		func(f *targets.Function) { f.IntBits = 64 },
	} {
		incomplete := slices.Clone(fs)
		mutate(&incomplete[2])
		got := CheckAll(ctx, incomplete, budget, success)
		outcomes(t, got[0], Unknown)
		outcomes(t, got[1], Unknown)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	for _, r := range CheckAll(ctx, fs, budget, never) {
		if !errors.Is(r.StopReason, context.Canceled) {
			t.Fatal(r)
		}
	}

	t.Run("order", func(t *testing.T) {
		var names []string
		var calls int
		r := CheckAll(t.Context(), fs, budget, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			if q.Kind == proof.Violation {
				names = append(names, q.Goal.Function)
			}
			if q.Kind == proof.CallPrecondition {
				calls++
			}
			return success(ctx, q)
		})
		if !slices.Equal(names, []string{"leaf", "leaf", "mid", "Root"}) || calls != 2 {
			t.Fatal(names, calls)
		}
		outcomes(t, r[0], Proven)
		outcomes(t, r[1], Proven)
		outcomes(t, r[2], Proven, Proven)
	})
	for _, tc := range []struct {
		name   string
		kind   proof.Kind
		answer solver.Status
		want   Status
	}{
		{"unconfirmed goal", proof.Violation, solver.Unknown, Unknown},
		{"coverage", proof.Coverage, solver.Unknown, Unknown},
		{"lost path", proof.Coverage, solver.Sat, Error},
		{"unknown at call", proof.CallPrecondition, solver.Unknown, Unknown},
		{"countermodel at call", proof.CallPrecondition, solver.Sat, Unknown},
		{"failed at call", proof.CallPrecondition, solver.Error, Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := CheckAll(t.Context(), fs, budget, func(ctx context.Context, q proof.Query) (solver.Result, error) {
				if q.Kind == tc.kind && (q.Kind != proof.Violation || q.Goal == fs[2].Goals[1].Key) {
					if tc.answer == solver.Error {
						return solver.Result{}, errors.New("transport failed")
					}
					return solver.Result{Status: tc.answer, Reason: "limit"}, nil
				}
				return success(ctx, q)
			})
			outcomes(t, r[0], Unknown)
			if tc.kind == proof.CallPrecondition {
				outcomes(t, r[1], tc.want)
				outcomes(t, r[2], Proven, Proven)
				var call *targets.CallError
				if !errors.As(r[1].StopReason, &call) || call.Position.Line != 6 || !strings.Contains(call.Message, "requires n > 0") {
					t.Fatal(r[1].StopReason)
				}
				reason := r[1].StopReason.Error()
				if tc.answer == solver.Unknown && !strings.Contains(reason, "solver unknown: limit") || tc.answer == solver.Error && !strings.Contains(reason, "transport failed") {
					t.Fatal(reason)
				}
			} else {
				outcomes(t, r[1], Unknown)
				first := tc.want
				if tc.kind == proof.Violation {
					first = Proven
				}
				outcomes(t, r[2], first, tc.want)
			}
		})
	}
}

func TestCallCyclesAndFailures(t *testing.T) {
	requireZ3(t)
	const src = `package p
//proof:ensures true
func a()(r int){return b()}
//proof:ensures true
func b()(r int){if false{return a()};return 1}
//proof:ensures true
func use()(r int){a();return 1}
//proof:ensures true
func consume()(r int){return proxy()}
//proof:ensures true
func proxy()(r int){return bad()}
//proof:ensures r == 7
//proof:ensures r == 8
func bad()(r int){return 7}
//proof:ensures true
func more()(r int){return impossible(1)}
//proof:requires x > 0
//proof:requires x <= 0
//proof:ensures r == x
func impossible(x int)(r int){return x}
//proof:ensures r == 1
func independent()(r int){return 1}
`
	for _, arch := range []string{"386", "amd64"} {
		fs := loadPackage(t, arch, map[string]string{"f.go": src}).Functions
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		r := CheckAll(ctx, fs, time.Second*5, nil)
		cancel()
		if len(r) != 9 {
			t.Fatal(len(r))
		}
		for _, i := range []int{0, 1, 2, 3, 4, 6} {
			outcomes(t, r[i], Unknown)
			var call *targets.CallError
			if !errors.As(r[i].StopReason, &call) || !call.Position.IsValid() || (i < 3 && !strings.Contains(call.Message, "cyclic")) {
				t.Fatal(r[i])
			}
		}
		outcomes(t, r[5], Proven, Violated)
		outcomes(t, r[7], Invalid)
		outcomes(t, r[8], Proven)
	}
}

func TestCallDeadline(t *testing.T) {
	fs := loadPackage(t, "386", map[string]string{"f.go": dependency}).Functions
	synctest.Test(t, func(t *testing.T) {
		const budget = 4500 * time.Millisecond
		var active context.Context
		var queries int
		r := CheckAll(t.Context(), fs, budget, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			if q.Kind == proof.Preconditions {
				d, ok := ctx.Deadline()
				if ctx == active || !ok || d.Sub(time.Now()) != budget {
					t.Fatal(ctx)
				}
				active = ctx
			}
			if ctx != active {
				t.Fatal("deadline reset")
			}
			queries++
			delay := time.Second
			if q.Kind == proof.CallPrecondition {
				delay = 3 * time.Second
			}
			select {
			case <-ctx.Done():
			case <-time.After(delay):
			}
			return success(ctx, q)
		})
		// Four queries for leaf, then preconditions + call + coverage for
		// mid. The last answer arrives at the deadline. Root cannot use it.
		if queries != 7 || !errors.Is(r[1].StopReason, context.DeadlineExceeded) {
			t.Fatal(queries, r)
		}
		outcomes(t, r[0], Unknown)
		outcomes(t, r[1], Unknown)
		outcomes(t, r[2], Proven, Proven)
	})
}

func TestCallExpansionLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		length int
		reason string
	}{
		{"deep", 33, "call depth limit 32"},
		{"wide", 10, "call expansion limit 1024"},
		{"repeat", 2, "call expansion limit 1024"},
		{"work", 2, "call expansion work limit 65536"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var src strings.Builder
			src.WriteString("package p\n//proof:ensures true\nfunc F0(x int)(r int){")
			if tc.name == "work" {
				src.WriteString(strings.Repeat("x=x;", 64))
			}
			src.WriteString("return x}\n")
			for i := 1; i <= tc.length; i++ {
				call := fmt.Sprintf("F%d(x)", i-1)
				switch tc.name {
				case "wide":
					call = call + "+" + call
				case "repeat", "work":
					// One invocation returns the result. Add enough discarded
					// calls to reach the limit, then cross it by one.
					limit := 1024
					if tc.name == "work" {
						limit = 65536 / (1 + 64 + 2) // one path, steps, input and output
					}
					call = strings.Repeat("F0(x);", limit-2+i) + "return F0(x)"
				}
				if tc.name == "deep" || tc.name == "wide" {
					call = "return " + call
				}
				fmt.Fprintf(&src, "//proof:ensures true\nfunc F%d(x int)(r int){%s}\n", i, call)
			}
			fs := loadPackage(t, "386", map[string]string{"p.go": src.String()}).Functions
			r := CheckAll(t.Context(), fs, 10*time.Second, success)
			if len(r) != tc.length+1 {
				t.Fatal(len(r))
			}
			for _, got := range r[:tc.length] {
				outcomes(t, got, Proven)
			}
			last := r[tc.length]
			outcomes(t, last, Unknown)
			if !strings.Contains(last.StopReason.Error(), tc.reason) {
				t.Fatal(last.StopReason)
			}
		})
	}
}
