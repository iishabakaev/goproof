package verify

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
)

func TestProofCacheBound(t *testing.T) {
	p := proofs{entries: make(map[string]cachedProof)}
	good := Result{
		Function: targets.Function{Goals: []targets.Condition{{}}},
		Version:  "5.4.1",
		Goals:    []Goal{{Status: Proven}},
	}
	for _, status := range []Status{Unknown, Invalid, Violated, Error} {
		bad := good
		bad.Goals = []Goal{{Status: status}}
		p.remember(string(status), bad)
	}
	stopped := good
	stopped.StopReason = context.DeadlineExceeded
	p.remember("late", stopped)
	if len(p.entries) != 0 {
		t.Fatal(p.entries)
	}
	for i := range proofCapacity + 1 {
		p.remember(strconv.Itoa(i), good)
	}
	if _, ok := p.lookup("0"); ok || len(p.entries) != proofCapacity {
		t.Fatalf("oldest entry retained: %v, size %d", ok, len(p.entries))
	}
	if _, ok := p.lookup(strconv.Itoa(proofCapacity)); !ok {
		t.Fatal("missing newest entry")
	}
}

func load(t *testing.T, arch, src string) targets.Function {
	t.Helper()
	r := loadPackage(t, arch, map[string]string{"f.go": src})
	if len(r.Functions) != 1 || r.Functions[0].Status != targets.Ready {
		t.Fatalf("expected one ready function: %+v", r)
	}
	return r.Functions[0]
}

func loadPackage(t *testing.T, arch string, files map[string]string) targets.Report {
	t.Helper()
	dir := t.TempDir()
	files = maps.Clone(files)
	files["go.mod"] = "module example.org\ngo 1.26.0\n"
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOFLAGS=", "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off")}
	r := targets.Collect(loader.Load(t.Context(), cfg, "."))
	if r.Incomplete() {
		t.Fatalf("incomplete: %+v", r)
	}
	return r
}

func outcomes(t *testing.T, r Result, want ...Status) {
	t.Helper()
	if len(r.Goals) != len(want) || len(r.Function.Goals) != len(want) {
		t.Fatalf("got %d goals, want %d", len(r.Goals), len(want))
	}
	for i, g := range r.Goals {
		known := want[i] == Proven || want[i] == Violated
		if g.Condition != r.Function.Goals[i] || g.Status != want[i] ||
			(g.Reason == nil) != known || (len(g.Witnesses) > 0) != (want[i] == Violated) {
			t.Fatalf("goal %d: %+v, want %s", i, g, want[i])
		}
		for _, w := range g.Witnesses {
			if w.Goal != g.Key || w.ConditionPos != g.Position || w.Condition != g.Directive.Expr {
				t.Fatalf("witness %+v for goal %+v", w, g.Condition)
			}
		}
	}
}

const choices = `package p
//line virtual.go:100
//proof:ensures r == x
//proof:ensures true
//proof:ensures !r
//proof:ensures r
//proof:ensures false
func F(x bool) (r bool) {
	if x { return true }
	return false
}
`

func TestPathLimit(t *testing.T) {
	for _, tc := range []struct {
		paths, calls int
		want         Status
	}{
		{127, 2 + 4*127, Proven},
		{128, 2 + 4*128, Proven},
		{129, 1, Unknown},
	} {
		f := load(t, "386", "package p\n"+strings.Repeat("//proof:ensures r == x\n", 4)+
			"func F(x bool) (r bool) {\n"+strings.Repeat("if x { return x }\n", tc.paths-1)+"return x\n}")
		calls := 0
		solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
			calls++
			if q.Kind == proof.Preconditions {
				return solver.Result{Status: solver.Sat, Version: "test"}, nil
			}
			return solver.Result{Status: solver.Unsat, Version: "test"}, nil
		}
		r := Check(t.Context(), f, time.Second, solve)
		outcomes(t, r, tc.want, tc.want, tc.want, tc.want)
		if calls != tc.calls || len(r.Errors) != 0 || r.Version != "test" {
			t.Fatalf("%d paths: %d calls, errors %v, version %q", tc.paths, calls, r.Errors, r.Version)
		}
		if tc.want == Unknown {
			for _, g := range r.Goals {
				if g.Reason != r.StopReason || g.Reason.Error() != "path limit 128, attempted 129" {
					t.Fatal(g.Reason)
				}
			}
		}
	}
}

func TestPrerequisites(t *testing.T) {
	f := load(t, "386", choices)
	for _, tc := range []struct {
		name   string
		kind   proof.Kind
		answer solver.Status
		want   Status
	}{
		{"contradiction", proof.Preconditions, solver.Unsat, Invalid},
		{"unknown inputs", proof.Preconditions, solver.Unknown, Unknown},
		{"missing path", proof.Coverage, solver.Sat, Error},
		{"unknown coverage", proof.Coverage, solver.Unknown, Unknown},
		{"malformed reply", proof.Preconditions, "", Error},
	} {
		t.Run(tc.name, func(t *testing.T) {
			solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
				a := solver.Result{Status: solver.Sat, Version: "test", Parameters: []string{"-in"}}
				if q.Kind == tc.kind {
					a.Status, a.Reason = tc.answer, "incomplete"
				} else if q.Kind != proof.Preconditions {
					t.Fatalf("unexpected query %s", q.Kind)
				}
				return a, nil
			}
			r := Check(t.Context(), f, time.Second, solve)
			outcomes(t, r, tc.want, tc.want, tc.want, tc.want, tc.want)
			if r.Version != "test" || !slices.Equal(r.Parameters, []string{"-in"}) || (len(r.Errors) != 0) != (tc.want == Error) {
				t.Fatal(r)
			}
			for _, g := range r.Goals {
				if tc.want == Unknown && !strings.Contains(g.Reason.Error(), "incomplete") {
					t.Fatal(g.Reason)
				}
			}
		})
	}
}

// Each return of F has just one possible input and output.
func model(x bool) solver.Result {
	return solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
		"arg0": {Bool: x}, "out": {Bool: x},
	}}
}

func answers(f targets.Function, q proof.Query) solver.Result {
	if q.Kind == proof.Preconditions {
		return solver.Result{Status: solver.Sat}
	}
	closed := solver.Result{Status: solver.Unsat}
	if q.Kind == proof.Coverage {
		return closed
	}
	open := solver.Result{Status: solver.Unknown, Reason: "resource limit"}
	// Columns correspond to the true and false branches, respectively.
	return map[targets.Key][2]solver.Result{
		f.Goals[0].Key: {closed, closed},
		f.Goals[1].Key: {{Status: solver.Unknown, Reason: "incomplete"}, closed},
		f.Goals[2].Key: {model(true), open},
		f.Goals[3].Key: {open, model(false)},
		f.Goals[4].Key: {model(true), model(false)},
	}[q.Goal][q.PathIndex]
}

func TestMixedPaths(t *testing.T) {
	f := load(t, "amd64", choices)
	r := Check(t.Context(), f, time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
		return answers(f, q), nil
	})
	outcomes(t, r, Proven, Unknown, Violated, Violated, Violated)
	if r.StopReason != nil || len(r.Errors) != 0 || r.Goals[1].Reason.Error() != "incomplete" {
		t.Fatal(r)
	}
	for i, path := range []int{0, 1, 0} {
		g := r.Goals[i+1]
		if len(g.Issues) != 1 {
			t.Fatal(g)
		}
		d := g.Issues[0]
		if d.Status != Unknown || d.PathIndex != path || d.ReturnPos.Line != 9+path ||
			d.ReturnPos.Filename != f.Goals[0].Key.File || d.Reason.Error() != []string{"incomplete", "resource limit", "resource limit"}[i] {
			t.Fatal(d)
		}
	}
	if len(r.Goals[4].Witnesses) != 2 {
		t.Fatal(r.Goals[4])
	}
	for i, w := range r.Goals[4].Witnesses {
		if w.ReturnPos.Line != 9+i || w.Inputs[0].Value != concrete.Boolean(i == 0) || w.Results[0].Value != w.Inputs[0].Value {
			t.Fatal(w)
		}
	}
}

func TestExactModelError(t *testing.T) {
	f := load(t, "amd64", choices)
	solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
		if q.Kind == proof.Violation {
			switch {
			case q.Goal == f.Goals[1].Key && q.PathIndex == 1:
				return model(false), nil // the promised tautology holds
			case q.Goal == f.Goals[2].Key && q.PathIndex == 0:
				return model(false), nil // wrong branch
			case q.Goal == f.Goals[4].Key && q.PathIndex == 1:
				a := model(false)
				a.Values["out"] = solver.Value{Bool: true} // first path already confirmed
				return a, nil
			}
		}
		return answers(f, q), nil
	}
	r := Check(t.Context(), f, time.Second, solve)
	outcomes(t, r, Proven, Error, Error, Violated, Violated)
	if len(r.Errors) != 3 || len(r.Goals[4].Witnesses) != 1 {
		t.Fatal(r)
	}
	for i, reason := range []string{"ensures holds", "branch", "claimed result"} {
		if !strings.Contains(r.Errors[i].Error(), reason) {
			t.Fatal(r.Errors)
		}
	}
	if !errors.Is(r.Goals[1].Reason, r.Errors[0]) || !errors.Is(r.Goals[2].Reason, r.Errors[1]) ||
		r.Goals[4].Issues[0].Status != Error || r.Goals[4].Issues[0].ReturnPos.Line != 10 {
		t.Fatal(r.Goals)
	}
}

func TestSolverFailure(t *testing.T) {
	f := load(t, "amd64", choices)
	failure := errors.New("broken solver")
	r := Check(t.Context(), f, time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
		if q.Goal == f.Goals[2].Key && q.PathIndex == 1 {
			return solver.Result{}, failure
		}
		return answers(f, q), nil
	})
	outcomes(t, r, Proven, Unknown, Violated, Error, Error)
	if len(r.Errors) != 1 || !errors.Is(r.Errors[0], failure) || r.Goals[1].Reason.Error() != "incomplete" ||
		!errors.Is(r.Goals[3].Reason, failure) || !errors.Is(r.Goals[4].Reason, failure) {
		t.Fatal(r)
	}

	f.Goals = nil
	r = Check(t.Context(), f, time.Second, nil)
	if len(r.Goals) != 0 || len(r.Errors) != 1 {
		t.Fatal(r)
	}
}

func TestSolverMetadata(t *testing.T) {
	f := load(t, "amd64", `package p
//proof:ensures !r
//proof:ensures r == x
//proof:ensures true
func F(x bool) (r bool) { return x }`)
	params := []string{"-in", "-smt2"}
	calls := 0
	r := Check(t.Context(), f, time.Second, func(_ context.Context, q proof.Query) (solver.Result, error) {
		calls++
		a := solver.Result{Status: solver.Unsat}
		switch {
		case q.Kind == proof.Preconditions:
			a.Status = solver.Sat
		case q.Goal == f.Goals[0].Key:
			a = model(true)
		case q.Goal == f.Goals[1].Key:
			params[1] = "-changed"
		}
		a.Version, a.Parameters = "custom", params
		return a, nil
	})
	outcomes(t, r, Violated, Error, Error)
	if calls != 4 || len(r.Errors) != 1 || !slices.Equal(r.Parameters, []string{"-in", "-smt2"}) ||
		len(r.Goals[0].Witnesses) != 1 || r.Goals[0].Witnesses[0].Results[0].Value != concrete.Boolean(true) {
		t.Fatal(calls, r)
	}
	for _, part := range []string{"violation", "-smt2", "-changed"} {
		if !strings.Contains(r.Errors[0].Error(), part) {
			t.Fatal(r.Errors)
		}
	}
}
