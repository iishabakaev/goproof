package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"

	"github.com/iishabakaev/goproof/internal/analyzer"
)

// Run from the repository root with Z3 on PATH:
//
//	z3 -version && go test -count=1 -v -run '^TestAnalyzer' ./cmd/goproof
func TestAnalyzerAllocate(t *testing.T) {
	testAllocate(t, buildVettool(t))
}

func buildVettool(t *testing.T) string {
	t.Helper()
	vettool := filepath.Join(t.TempDir(), "vettool.exe")
	cmd := exec.Command("go", "build", "-o", vettool, "./testdata/vettool")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build singlechecker: %v\n%s", err, out)
	}
	return vettool
}

// Keep the expressions and physical line numbers intact. Each block comment
// on the package line points forward to a different ensures.
func allocateWants(source string, violated []string) string {
	var wants strings.Builder
	for i, goal := range allocateGoals {
		if slices.Contains(violated, goal) {
			fmt.Fprintf(&wants, " /* want +%d \"^Violated allocate[.]Allocate \" */", 7+i)
		}
	}
	return strings.Replace(source, "\n", wants.String()+"\n", 1)
}

// analysistest checks for missing and extra diagnostics. Also expose physical
// byte columns and the full messages for comparison with the other drivers.
func analyzeModule(t *testing.T, dir string, a *analysis.Analyzer) []string {
	t.Helper()
	results := analysistest.Run(t, dir, a, ".")
	if len(results) != 1 || results[0].Action.Err != nil {
		t.Fatalf("expected one successful analysis, got %v", results)
	}
	act := results[0].Action
	var lines []string
	for _, d := range act.Diagnostics {
		pos := act.Package.Fset.PositionFor(d.Pos, false)
		pos.Filename = filepath.Base(pos.Filename)
		lines = append(lines, pos.String()+": "+d.Message)
	}
	return lines
}

func (edit allocateEdit) checkDrivers(t *testing.T, vettool, dir string, max int64, fixed *allocateInput, violated []string) {
	t.Helper()
	check := func(driver string, lines []string) {
		t.Helper()
		if len(lines) != len(violated) {
			t.Fatalf("%s: want %d violations, got %q", driver, len(violated), lines)
		}
		for index, goal := range allocateGoals {
			if !slices.Contains(violated, goal) {
				continue
			}
			pos := fmt.Sprintf("allocate.go:%d:1", 8+index)
			prefix := pos + ": Violated allocate.Allocate " + goal + " "
			i := slices.IndexFunc(lines, func(s string) bool { return strings.HasPrefix(s, prefix) })
			if i < 0 {
				t.Fatalf("%s: missing %q in %q", driver, prefix, lines)
			}
			// Different solver runs may choose different satisfying inputs.
			var in allocateInput
			if _, err := fmt.Sscanf(lines[i][len(prefix):], "used=%d limit=%d amount=%d", &in.used, &in.limit, &in.amount); err != nil {
				t.Fatalf("%s: %v in %q", driver, err, lines[i])
			}
			guard, taken, ret, result := edit.replay(t, max, goal, in, fixed)
			want := fmt.Sprintf("%sused=%d limit=%d amount=%d (%s)=%t result=%d ensures %s return %s",
				prefix, in.used, in.limit, in.amount, guard, taken, result, filepath.Join(dir, pos), filepath.Join(dir, "allocate.go:"+ret))
			if lines[i] != want {
				t.Fatalf("%s: got %q, want %q", driver, lines[i], want)
			}
		}
	}
	check("analysistest", analyzeModule(t, dir, analyzer.New(30*time.Second, nil)))
	out, stderr, code := runCLI(t, "go", dir, nil, "vet", "-vettool="+vettool, ".")
	if (code == 0) != (len(violated) == 0) {
		t.Fatalf("go vet exit %d, want %d violations\n%s%s", code, len(violated), out, stderr)
	}
	var lines []string
	for line := range strings.Lines(out + stderr) {
		// Allow a package heading before the diagnostics.
		line = strings.TrimSpace(line)
		if line != "# example.org/test" {
			lines = append(lines, strings.TrimPrefix(line, "./"))
		}
	}
	check("go vet", lines)
}

func TestAnalyzerDiagnostics(t *testing.T) {
	bin := buildCLI(t)
	t.Setenv("CGO_ENABLED", "0")
	t.Setenv("GOFLAGS", "")
	const plain = "func Plain() {}\n"
	const identity = "func Same(x int) (r int) { return x }\n"
	for _, tc := range []struct {
		name, src       string
		code            int
		cli, diagnostic string
	}{
		{"contradiction", `package p
// want +1 "Invalid p.Same: unsatisfiable preconditions"
//proof:requires x >= 0
//proof:requires x < 0
//proof:ensures r == x
` + identity, 3, "Invalid p.Same ensures r == x: unsatisfiable preconditions", "p.go:3:1: Invalid p.Same: unsatisfiable preconditions"},
		{"typo", `package p
// want +1 "Invalid p.Same: неизвестное ключевое слово"
//proof:enures r == x
` + identity, 3, "p.go:3:1: Invalid p.Same:", "p.go:3:1: Invalid p.Same: неизвестное ключевое слово"},
		{"unsupported", `package p
//proof:ensures r == x
func Same(x int) (r int) {
	for { return x } // want "Unknown p.Same: циклы"
}
`, 2, "p.go:4:2: Unknown p.Same:", "p.go:4:2: Unknown p.Same: циклы не поддерживаются"},
		{"noContracts", "package p\n" + plain, 2, "summary: NoTargets", ""},
		{"skipped", "package p\n//proof:ensures r == x\n" + identity + plain, 0, "function p.Plain: Skipped", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "contradiction" || tc.name == "skipped" {
				selectionZ3(t)
			}
			dir := tempModule(t)
			writeSource(t, dir, "p.go", tc.src)
			out, stderr, code := runCLI(t, bin, dir, nil, ".")
			if code != tc.code || stderr != "" || !strings.Contains(out, tc.cli) {
				t.Fatalf("exit %d, want %d with %q\n%s%s", code, tc.code, tc.cli, out, stderr)
			}
			got := analyzeModule(t, dir, analyzer.New(30*time.Second, nil))
			if tc.diagnostic != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tc.diagnostic)) {
				t.Fatalf("got %q, want %q", got, tc.diagnostic)
			}
		})
	}
}

func TestAnalyzerSolverOutcomes(t *testing.T) {
	t.Setenv("CGO_ENABLED", "0")
	t.Setenv("GOFLAGS", "")
	testFailureSolverOutcomes(t, true)
}

// Keep the solver, inputs and expected CLI outcomes from the failure tests.
// The analyzer attaches an error to the declaration and a timeout to the goal.
func solverWants(src string, mixed bool, goal string) string {
	var wants string
	line := 3
	if mixed {
		wants = ` /* want +2 "Violated p[.]Defect r != x x=true r=true ensures .*p[.]go:3:1 return .*p[.]go:5:2" */`
		line += strings.Count(failureDefect, "\n")
	}
	switch {
	case strings.HasPrefix(goal, "Unknown(timeout)"):
		wants += fmt.Sprintf(` /* want +%d "Unknown[(]timeout[)] p[.]Checked ensures r == x: context deadline exceeded" */`, line-1)
	case strings.HasPrefix(goal, "Unknown"):
		wants += fmt.Sprintf(` /* want +%d "Unknown p[.]Checked ensures r == x: preconditions: undecided" */`, line-1)
	case strings.HasPrefix(goal, "Error"):
		_, reason, _ := strings.Cut(goal, ": ")
		wants += fmt.Sprintf(` /* want +%d "Error p[.]Checked: %s" */`, line, reason)
	}
	return strings.Replace(src, "\n", wants+"\n", 1)
}
