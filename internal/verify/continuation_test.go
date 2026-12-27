package verify

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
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

type boolRun struct {
	result    bool
	line, col int
	trace     string
	goals     []bool
}

// The reference executes only these fixed Go functions. Record each test
// before short-circuiting so skipped inner branches never enter the trace.
func (r *boolRun) test(line int, name string, value bool) bool {
	r.trace += fmt.Sprintf("%d:%s=%t ", line, name, value)
	return value
}

func repeated(n int, early, late bool) (string, func([]bool) boolRun) {
	src := "package p\n//proof:ensures r == x\nfunc F(x,y bool)(r bool){\n" +
		strings.Repeat("if x { if y { return true } }\n", n) + "return x\n}"
	if early {
		src = strings.Replace(src, "return true", "return false", 1)
	}
	if late {
		src = strings.Replace(src, "return x", "return !x", 1)
	}
	return src, func(in []bool) boolRun {
		x, y := in[0], in[1]
		var r boolRun
		for i := 0; i < n; i++ {
			if r.test(4+i, "x", x) && r.test(4+i, "y", y) {
				r.result, r.line, r.col = !(early && i == 0), 4+i, 15
				r.goals = []bool{r.result == x}
				return r
			}
		}
		r.result, r.line, r.col = x != late, 4+n, 1
		r.goals = []bool{r.result == x}
		return r
	}
}

const independentSource = `package p
//proof:ensures r == x
//proof:ensures r
//proof:ensures !r
//proof:ensures r != x
func F(x,y,z,u,v bool)(r bool){
if y { if z { return x }; if z { return !x } }
if u { if v { return x } }
return x
}`

func independent(in []bool, repeatZ bool) boolRun {
	x, y, z, u, v := in[0], in[1], in[2], in[3], in[4]
	r := boolRun{result: x, goals: []bool{true, x, !x, false}}
	if r.test(7, "y", y) {
		if r.test(7, "z", z) {
			r.line, r.col = 7, 15
			return r
		}
		if repeatZ && r.test(7, "z", z) {
			panic("unreachable repeated condition")
		}
	}
	if r.test(8, "u", u) && r.test(8, "v", v) {
		r.line, r.col = 8, 15
	} else {
		r.line, r.col = 9, 1
	}
	return r
}

func branchTrace(f targets.Function, branches []paths.Branch) string {
	var r boolRun
	for _, b := range branches {
		pos := f.Package.FileSet.PositionFor(b.Cond.Pos(), false)
		r.test(pos.Line, b.Cond.(*ast.Ident).Name, b.Taken)
	}
	return r.trace
}

func TestZ3Continuations(t *testing.T) {
	requireZ3(t)
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			for _, n := range []int{0, 1, 2, 4, 6, 8} {
				t.Run(fmt.Sprintf("F%d", n), func(t *testing.T) {
					src, run := repeated(n, false, false)
					checkRuns(t, load(t, arch, src), "xy", run, (2<<n)-1)
				})
			}
			for _, mutation := range []string{"early", "late"} {
				t.Run(mutation, func(t *testing.T) {
					src, run := repeated(2, mutation == "early", mutation == "late")
					checkRuns(t, load(t, arch, src), "xy", run, 7)
				})
			}
			t.Run("independent", func(t *testing.T) {
				src := strings.Replace(independentSource, "; if z { return !x }", "", 1)
				checkRuns(t, load(t, arch, src), "xyzuv", func(in []bool) boolRun { return independent(in, false) }, 7)
			})
			t.Run("unreachable", func(t *testing.T) {
				checkRuns(t, load(t, arch, independentSource), "xyzuv", func(in []bool) boolRun { return independent(in, true) }, 8)
			})
		})
	}
}

func checkRuns(t *testing.T, f targets.Function, names string, run func([]bool) boolRun, count int) {
	// One model per failing path, even when several inputs take that path.
	failures := make([]map[string]bool, len(f.Goals))
	want := make([]Status, len(f.Goals))
	for i := range want {
		failures[i] = make(map[string]bool)
		want[i] = Proven
	}
	for mask := 0; mask < 1<<len(names); mask++ {
		in := make([]bool, len(names))
		args := make([]concrete.Value, len(names))
		for i := range in {
			in[i] = mask&(1<<i) != 0
			args[i] = concrete.Boolean(in[i])
		}
		ref := run(in)
		got, err := concrete.Evaluate(t.Context(), f, args)
		if err != nil {
			t.Fatalf("%v: %v", in, err)
		}
		var branches []paths.Branch
		for _, b := range got.Path {
			branches = append(branches, paths.Branch{Cond: b.If.Cond, Taken: b.Taken})
		}
		pos := f.Package.FileSet.PositionFor(got.Return.Pos(), false)
		trace := branchTrace(f, branches)
		// Match exactly one syntactic history, including on the large
		// fixture where proof.Check must stop before checking coverage.
		matches := 0
		err = paths.Walk(t.Context(), f, func(p paths.Path) error {
			if p.Return == got.Return && slices.Equal(p.Branches, branches) {
				matches++
			}
			return nil
		})
		if err != nil || matches != 1 {
			t.Fatalf("%v: %d matching paths for %s, error %v", in, matches, trace, err)
		}
		if trace != ref.trace || pos.Line != ref.line || pos.Column != ref.col || got.Results[0] != concrete.Boolean(ref.result) || !slices.Equal(got.Ensures, ref.goals) {
			t.Fatalf("%v: got %s%v result %v goals %v, want %+v", in, trace, pos, got.Results[0], got.Ensures, ref)
		}
		for j, ok := range ref.goals {
			if !ok {
				failures[j][ref.trace] = true
				want[j] = Violated
			}
		}
	}

	var calls []proof.Kind
	r := Check(t.Context(), f, 30*time.Second, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		calls = append(calls, q.Kind)
		return solver.Query(ctx, q.Formula, q.Variables)
	})
	if len(r.Errors) != 0 {
		t.Fatal(r.Errors)
	}
	if count > 128 {
		outcomes(t, r, Unknown)
		var limit *proof.PathLimitError
		if !errors.As(r.StopReason, &limit) || limit.Limit != 128 || limit.Attempted != 129 || r.Goals[0].Reason.Error() != "path limit 128, attempted 129" || !slices.Equal(calls, []proof.Kind{proof.Preconditions}) {
			t.Fatalf("stop %v, queries %v", r.StopReason, calls)
		}
		return
	}
	outcomes(t, r, want...)
	if len(calls) != 2+count*len(want) || calls[0] != proof.Preconditions || calls[1] != proof.Coverage || r.StopReason != nil {
		t.Fatalf("stop %v, queries %v", r.StopReason, calls)
	}
	for j, g := range r.Goals {
		if len(g.Issues) != 0 {
			t.Fatal(g.Issues)
		}
		for _, w := range g.Witnesses {
			checkBoolWitness(t, f, names, run, j, w, failures[j])
		}
		if len(failures[j]) != 0 {
			t.Fatalf("goal %d missing witnesses for %v", j, failures[j])
		}
	}
}

func checkBoolWitness(t *testing.T, f targets.Function, names string, run func([]bool) boolRun, j int, w *witness.Witness, missing map[string]bool) {
	t.Helper()
	if len(w.Inputs) != len(names) {
		t.Fatal(w.Inputs)
	}
	in := make([]bool, len(names))
	for i, arg := range w.Inputs {
		in[i] = arg.Value.Bool
		if arg.Name != string(names[i]) || arg.Value != concrete.Boolean(in[i]) {
			t.Fatal(arg)
		}
	}
	ref := run(in)
	file := f.Package.Files[0].Name
	if ref.goals[j] || !missing[ref.trace] || branchTrace(f, w.Path.Branches) != ref.trace ||
		w.Results[0].Value != concrete.Boolean(ref.result) || w.ReturnPos.Filename != file || w.ReturnPos.Line != ref.line || w.ReturnPos.Column != ref.col ||
		w.ConditionPos.Filename != file || w.ConditionPos.Line != 2+j || w.ConditionPos.Column != 1 {
		t.Fatalf("goal %d input %v: got %+v, want %+v", j, in, w, ref)
	}
	delete(missing, ref.trace)
}

func TestContinuationStops(t *testing.T) {
	src, _ := repeated(8, false, false)
	f := load(t, "386", src)
	expired := Check(t.Context(), f, 0, func(context.Context, proof.Query) (solver.Result, error) {
		t.Fatal("query after deadline")
		return solver.Result{}, nil
	})
	outcomes(t, expired, Unknown)
	if !errors.Is(expired.StopReason, context.DeadlineExceeded) || len(expired.Errors) != 0 {
		t.Fatal(expired)
	}

	src, _ = repeated(2, false, false)
	f = load(t, "386", src)
	var calls []proof.Kind
	open := Check(t.Context(), f, 30*time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
		calls = append(calls, q.Kind)
		if q.Kind == proof.Preconditions {
			return solver.Result{Status: solver.Sat}, nil
		}
		return solver.Result{Status: solver.Unknown, Reason: "resource limit"}, nil
	})
	outcomes(t, open, Unknown)
	if !slices.Equal(calls, []proof.Kind{proof.Preconditions, proof.Coverage}) || len(open.Errors) != 0 || open.StopReason == nil || open.StopReason.Error() != "coverage: resource limit" {
		t.Fatal(calls, open)
	}
}

func TestZ3ContinuationBadModel(t *testing.T) {
	requireZ3(t)
	src, _ := repeated(2, true, false)
	f := load(t, "amd64", src)
	r := Check(t.Context(), f, 30*time.Second, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		a, err := solver.Query(ctx, q.Formula, q.Variables)
		if q.Kind == proof.Violation && a.Status == solver.Sat {
			a.Values["out"] = solver.Value{Bool: true} // x=y=true returns false.
		}
		return a, err
	})
	outcomes(t, r, Error)
	if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Error(), "claimed result") {
		t.Fatal(r.Errors)
	}
}
