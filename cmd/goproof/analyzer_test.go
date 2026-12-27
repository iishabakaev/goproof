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
	"github.com/iishabakaev/goproof/report"
)

// Run from the repository root with Z3 on PATH:
//
//	z3 -version && go test -count=1 -v -run '^TestAnalyzer' ./cmd/goproof
func TestAnalyzerAllocate(t *testing.T) {
	testAllocate(t, buildVettool(t))
}

func TestAnalyzerTestBindings(t *testing.T) {
	selectionZ3(t)
	bin, vet := buildCLI(t), buildVettool(t)
	const src = `package p
const want = true // want +1 "Violated p.Direct r == true r=false"
//proof:ensures r == true
func Direct()(r bool){return false}
//proof:ensures r == true
func Good()(r bool){return !false} // want +1 "Invalid p.Missing: unknown name"
//proof:ensures r == onlyTest
func Missing()(r int){return 1} // want +1 "Violated p.Body !r r=true"
//proof:ensures !r
func Body()(r bool){return true} // want +1 "Violated p.Indirect r == want r=false"
//proof:ensures r == want
func Indirect()(r bool){return false}
`
	const extra = "package p\nconst true = false\nconst onlyTest = 1\n"
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			t.Setenv("GOOS", "linux")
			t.Setenv("GOARCH", arch)
			t.Setenv("CGO_ENABLED", "0")
			t.Setenv("GOFLAGS", "")
			dir := tempModule(t)
			writeSource(t, dir, "p.go", src)
			a := analyzer.New(30*time.Second, nil)
			for _, tests := range []bool{false, true} {
				if tests {
					writeSource(t, dir, "p_test.go", extra)
				}
				out, stderr, code := runCLI(t, bin, dir, nil, "-json", ".")
				doc := decodeReport(t, out)
				if code != 3 || stderr != "" || doc.Incomplete || len(doc.Packages) != 1 {
					t.Fatal(code, out, stderr)
				}
				var statuses []report.Status
				for _, f := range doc.Packages[0].Functions {
					statuses = append(statuses, f.Status)
				}
				if !slices.Equal(statuses, []report.Status{report.Violated, report.Proven, report.Invalid, report.Violated, report.Violated}) {
					t.Fatalf("CLI with tests=%t: %s", tests, out)
				}
				out, stderr, code = runCLI(t, "go", dir, nil, "vet", "-vettool="+vet, ".")
				got := out + stderr
				if code != 1 || strings.Count(got, " p.") != 4 {
					t.Errorf("vet with tests=%t: exit %d: %s", tests, code, got)
				}
				for _, want := range []string{
					"p.go:3:1: Violated p.Direct r == true r=false",
					`p.go:7:22: Invalid p.Missing: unknown name "onlyTest"`,
					"p.go:9:1: Violated p.Body !r r=true",
					"p.go:11:1: Violated p.Indirect r == want r=false",
				} {
					if !strings.Contains(got, want) {
						t.Errorf("vet with tests=%t: missing %q in %s", tests, want, got)
					}
				}
				// Reuse a single analyzer across ordinary and augmented passes.
				results := analysistest.Run(t, dir, a, ".")
				if !slices.ContainsFunc(results, func(r *analysistest.Result) bool {
					return r.Action.Package.Name == "p" && (len(r.Action.Package.Syntax) == 2) == tests && len(r.Diagnostics) == 4
				}) {
					t.Errorf("missing diagnostics for package with tests=%t", tests)
				}
			}
		})
	}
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
