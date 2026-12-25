package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/iishabakaev/goproof/internal/analyzer"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
)

const failureDefect = `//proof:requires x
//proof:ensures r != x
func Defect(x bool) (r bool) {
	return x
}
`

func requireFailureText(t *testing.T, out string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(out, part) {
			t.Errorf("missing %q in report:\n%s", part, out)
		}
	}
}

func requireFailureWitness(t *testing.T, out string) {
	t.Helper()
	requireFailureText(t, out, "function p.Defect: Violated", "Violated p.Defect ensures r != x",
		"p.go:5:2: Violated p.Defect\n", "p.go:3:1: r != x\n    x=true\n    r=true")
}

func TestFailureCLI(t *testing.T) {
	bin := buildCLI(t)
	dir := tempModule(t)
	writeSource(t, dir, "p.go", "package p\n"+failureDefect)
	broken := filepath.Join(dir, "broken")
	if err := os.Mkdir(broken, 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(t, broken, "bad.go", "package broken\nvar _ = missingName\n")

	check := func(t *testing.T, env []string, pattern string, want int) string {
		t.Helper()
		out, stderr, code := runCLI(t, bin, dir, env, pattern)
		if code != want || stderr != "" {
			t.Fatalf("exit %d, want %d, stderr %q\n%s", code, want, stderr, out)
		}
		if want == 3 {
			requireFailureText(t, out, "summary: Error", "incomplete=true")
		}
		return out
	}
	t.Run("broken package", func(t *testing.T) {
		out := check(t, nil, "./broken", 3)
		requireFailureText(t, out, "Error:", "bad.go:2:", "undefined: missingName")
	})
	t.Run("missing Z3", func(t *testing.T) {
		goOnly := "PATH=" + filepath.Join(runtime.GOROOT(), "bin")
		out := check(t, []string{goOnly}, ".", 3)
		requireFailureText(t, out, "function p.Defect: Error", "Error p.Defect ensures r != x: preconditions: z3:")
	})
	t.Run("broken package with violation from Z3", func(t *testing.T) {
		if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
			t.Skip("requires real Z3")
		}
		out := check(t, nil, ".", 1)
		requireFailureText(t, out, "summary: Violated", "incomplete=false")
		requireFailureWitness(t, out)
		out = check(t, nil, "./...", 3)
		requireFailureText(t, out, "bad.go:2:", "undefined: missingName")
		requireFailureWitness(t, out)
	})
}

func TestFailureSolverOutcomes(t *testing.T) {
	testFailureSolverOutcomes(t, false)
}

func testFailureSolverOutcomes(t *testing.T, withAnalyzer bool) {
	const checked = `//proof:requires x
//proof:ensures r == x
func Checked(x bool) (r bool) { return x }
`
	load := func(t *testing.T, dir string, names ...string) targets.Report {
		t.Helper()
		cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")}
		in := targets.Collect(loader.Load(t.Context(), cfg, "."))
		if in.Incomplete() || len(in.Functions) != len(names) {
			t.Fatalf("load failed: %+v", in)
		}
		for i, f := range in.Functions {
			if f.Status != targets.Ready || f.Decl.Name.Name != names[i] {
				t.Fatalf("expected ready function %s: %+v", names[i], f)
			}
		}
		return in
	}
	const alone, mixed = checked, failureDefect + checked
	// This exact execution violates Defect's promise but satisfies Checked's.
	model := solver.Result{Status: solver.Sat, Values: map[string]solver.Value{
		"arg0": {Bool: true}, "out": {Bool: true},
	}}
	unknown := func(_ context.Context, q proof.Query) (solver.Result, error) {
		if q.Kind != proof.Preconditions {
			return solver.Result{}, errors.New("unexpected query after unknown preconditions")
		}
		return solver.Result{Status: solver.Unknown, Reason: "undecided"}, nil
	}
	onViolation := func(answer solver.Result) proof.Solve {
		return func(ctx context.Context, q proof.Query) (solver.Result, error) {
			switch q.Kind {
			case proof.Preconditions:
				return solver.Result{Status: solver.Sat}, nil
			case proof.Coverage:
				return solver.Result{Status: solver.Unsat}, nil
			case proof.Violation:
				if q.Goal.Function == "Defect" {
					return model, nil
				}
				if answer.Reason == "timeout" {
					<-ctx.Done() // synctest advances to the function deadline.
				}
				return answer, nil
			default:
				return solver.Result{}, errors.New("unexpected query")
			}
		}
	}
	timeout := onViolation(solver.Result{Status: solver.Unknown, Reason: "timeout"})
	malformed := onViolation(solver.Result{Status: "garbled"})
	const budget = time.Second
	for _, tc := range []struct {
		name          string
		input         string
		solve         proof.Solve
		code          int
		summary, goal string
	}{
		{"proof", alone, onViolation(solver.Result{Status: solver.Unsat}), 0, "Proven", "Proven p.Checked ensures r == x"},
		{"unknown preconditions", alone, unknown, 2,
			"Unknown", "Unknown p.Checked ensures r == x (open): preconditions: undecided"},
		{"timeout", alone, timeout, 2,
			"Unknown", "Unknown(timeout) p.Checked ensures r == x (open)"},
		{"violation then timeout", mixed, timeout, 1,
			"Violated", "Unknown(timeout) p.Checked ensures r == x (open)"},
		{"malformed reply", alone, malformed, 3,
			"Error", "Error p.Checked ensures r == x: violation: unexpected solver status"},
		{"violation then malformed reply", mixed, malformed, 3,
			"Error", "Error p.Checked ensures r == x: violation: unexpected solver status"},
		{"false witness", alone, onViolation(model), 3, "Error", "Error p.Checked ensures r == x: ensures holds"},
		{"violation then false witness", mixed, onViolation(model), 3, "Error", "Error p.Checked ensures r == x: ensures holds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempModule(t)
			src := "package p\n" + tc.input
			names := []string{"Checked"}
			if tc.input == mixed {
				names = []string{"Defect", "Checked"}
			}
			if withAnalyzer {
				src = solverWants(src, tc.input == mixed, tc.goal)
			}
			writeSource(t, dir, "p.go", src)
			input := load(t, dir, names...)
			synctest.Test(t, func(t *testing.T) {
				var results []verify.Result
				for _, f := range input.Functions {
					results = append(results, verify.Check(t.Context(), f, budget, tc.solve))
				}
				s := report.Summarize(input, results)
				out := report.Text(s, report.Run{Solver: "test", Budget: budget})
				if code := s.ExitCode(); code != tc.code {
					t.Fatalf("exit %d, want %d\n%s", code, tc.code, out)
				}
				requireFailureText(t, out, "summary: "+tc.summary, tc.goal)
				if tc.code == 3 {
					requireFailureText(t, out, "function p.Checked: Error", "incomplete=true")
				}
				if len(input.Functions) == 2 {
					requireFailureWitness(t, out)
				}
				if strings.Contains(out, "Violated p.Checked") || strings.Contains(out, "Invalid") ||
					strings.Contains(out, "unsatisfiable preconditions") || tc.code != 0 && strings.Contains(out, "Proven") {
					t.Fatalf("unexpected conclusion:\n%s", out)
				}
				if withAnalyzer {
					analyzeModule(t, dir, analyzer.New(budget, tc.solve))
				}
			})
		})
	}
}
