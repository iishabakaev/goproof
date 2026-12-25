//go:build gcl_e2e

package main

import (
	"encoding/json"
	"fmt"
	"go/token"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type gclCase struct {
	name, source   string
	arch, tags     string
	linters        string
	zero, noZ3     bool
	cliCode        int
	status, reason string
	fixed          *allocateInput
	violated       []string
}

// Build examples/golangci-lint/custom-gcl from this checkout first.
func TestCustomGCL(t *testing.T) {
	example, err := filepath.Abs("../../examples/golangci-lint")
	if err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(filepath.Join(example, ".golangci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	cli := buildCLI(t)
	lint := filepath.Join(example, "custom-gcl")
	dir := tempModule(t)
	file := filepath.Join(dir, "allocate.go")
	// Keep the module buildable without the tagged file. Only govet reports this.
	writeSource(t, dir, "other.go", "package allocate\nfunc Other(x int) { x = x }\n")

	// Neither the host PATH nor the directory containing the CLI is visible.
	goOnly, solver := t.TempDir(), t.TempDir()
	if err := os.Symlink(filepath.Join(runtime.GOROOT(), "bin", "go"), filepath.Join(goOnly, "go")); err != nil {
		t.Fatal(err)
	}
	z3, err := exec.LookPath("z3")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(z3, filepath.Join(solver, "z3")); err != nil {
		t.Fatal(err)
	}

	original := string(data)
	broken := strings.Replace(original, allocateAlwaysSum.before, allocateAlwaysSum.after, 1)
	fixInputs := func(src string, in allocateInput) string {
		return strings.NewReplacer(
			"used >= 0", fmt.Sprintf("used == %d", in.used),
			"limit >= used", fmt.Sprintf("limit == %d", in.limit),
			"amount >= 0", fmt.Sprintf("amount == %d", in.amount),
		).Replace(src)
	}
	refusal := &allocateInput{8, 10, 5}
	fixed := fixInputs(broken, *refusal)
	// Replace the doc line to keep the physical goal and return positions.
	tagged := "//go:build quota\n\npackage allocate\n" + strings.SplitN(fixed, "\n", 4)[3]
	max32 := &allocateInput{math.MaxInt32, math.MaxInt32, 1}
	overflow := fixInputs(strings.Replace(original, allocateSumGuard.before, allocateSumGuard.after, 1), *max32)
	refuted := []string{allocateUpper, allocateReject}
	const neighbor = "govet other.go:2:21: assign: self-assignment of x"
	const invalid = `allocate.go:8:27: Invalid allocate.Allocate: unknown name "missing"`
	const unsupported = "allocate.go:14:15: Unknown allocate.Allocate: недопустимый бинарный оператор /"
	const missing = `allocate.go:12:1: Error allocate.Allocate: preconditions: z3: exec: "z3": executable file not found in $PATH`

	for _, tc := range []gclCase{
		{name: "original", source: original, status: "Proven"},
		{name: "alwaysSum", source: broken, cliCode: 1, status: "Violated", violated: []string{allocateUpper, allocateLower, allocateReject}},
		{name: "restored", source: original, status: "Proven"},
		{name: "refusal", source: fixed, cliCode: 1, status: "Violated", fixed: refusal, violated: refuted},
		{name: "disabled", source: fixed, linters: "govet", cliCode: 1, status: "Violated", fixed: refusal, violated: refuted},
		{name: "together", source: fixed, linters: "goproof,govet", cliCode: 1, status: "Violated", fixed: refusal, violated: refuted},
		{name: "included", source: tagged, tags: "quota", cliCode: 1, status: "Violated", fixed: refusal, violated: refuted},
		{name: "excluded", source: tagged, cliCode: 2, status: "NoTargets"},
		{name: "386", source: overflow, arch: "386", cliCode: 1, status: "Violated", fixed: max32, violated: []string{allocateLower, allocateReject}},
		{name: "amd64", source: overflow, arch: "amd64", status: "Proven", fixed: max32},
		{name: "invalid", source: strings.Replace(original, allocateUpper, "result <= missing", 1), cliCode: 3, status: "Invalid", reason: invalid},
		{name: "unsupported", source: strings.Replace(original, "return used", "return used / 2", 1), cliCode: 2, status: "Unknown", reason: unsupported},
		{name: "timeout", source: original, zero: true, cliCode: 2, status: "Unknown"},
		{name: "missingZ3", source: original, noZ3: true, cliCode: 3, status: "Error", reason: missing},
		{name: "plain", source: "package allocate\n", cliCode: 2, status: "NoTargets"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.arch == "" {
				tc.arch = "amd64"
			}
			width, max := 64, int64(math.MaxInt64)
			if tc.arch == "386" {
				width, max = 32, math.MaxInt32
			}
			path := goOnly
			if !tc.noZ3 {
				path += string(os.PathListSeparator) + solver
			}
			env := []string{"GOOS=linux", "GOARCH=" + tc.arch, "PATH=" + path}
			budget := "30s"
			if tc.zero {
				budget = "0s"
			}
			writeSource(t, dir, "allocate.go", tc.source)
			writeSource(t, dir, ".golangci.yml", strings.Replace(string(config), "budget: 30s", "budget: "+budget, 1))
			out, stderr, code := runCLI(t, cli, dir, env, "-timeout="+budget, "-tags="+tc.tags, ".")
			if code != tc.cliCode || stderr != "" || !strings.Contains(out, "summary: "+tc.status+" ") ||
				!strings.Contains(out, fmt.Sprintf("GOOS=linux GOARCH=%s int=%d ", tc.arch, width)) {
				t.Fatalf("CLI exit %d, want %d %s, stderr %q\n%s", code, tc.cliCode, tc.status, stderr, out)
			}

			want := tc.expectedIssues(t, file, out, max)
			if tc.linters != "" {
				want = append(want, neighbor)
			}
			issues, exit := runCustomGCL(t, lint, dir, env, tc.tags, tc.linters)
			t.Logf("CLI %d %s, custom-gcl %d: %q", code, tc.status, exit, issues)
			if tc.fixed == nil && tc.status == "Violated" {
				for i, issue := range issues {
					issues[i] = checkFreeSum(t, issue)
				}
			}
			if tc.linters == "govet" {
				if matchGCL(exit, issues, want) {
					t.Fatal("govet alone passed the check for both GoProof violations")
				}
				want = []string{neighbor}
			}
			if !matchGCL(exit, issues, want) {
				t.Fatalf("unexpected custom-gcl result, want %q", want)
			}
		})
	}
}

// Check the independent CLI report before using it as the reference for
// the complete set of GoProof issues that must survive the lint filters.
func (tc gclCase) expectedIssues(t *testing.T, file, out string, max int64) []string {
	t.Helper()
	prefix := filepath.Dir(file) + string(os.PathSeparator)
	var want []string
	switch {
	case tc.status == "NoTargets":
		if strings.Contains(out, " ensures ") || strings.Contains(out, "allocate.Allocate") ||
			!strings.Contains(out, "function allocate.Other: Skipped") {
			t.Fatal(out)
		}
		return nil
	case tc.reason != "":
		if !strings.Contains(out, prefix+tc.reason+"\n") {
			t.Fatal(out)
		}
		return []string{"goproof " + tc.reason}
	case tc.zero:
		for i, goal := range []string{allocateUpper, allocateLower, allocateAccept, allocateReject} {
			head := fmt.Sprintf("allocate.go:%d:1: Unknown(timeout) allocate.Allocate ensures %s", 8+i, goal)
			if !strings.Contains(out, prefix+head+" (open): context deadline exceeded\n") {
				t.Fatal(out)
			}
			want = append(want, "goproof "+head+": context deadline exceeded")
		}
		return want
	}

	edit := allocateAlwaysSum
	evidence, ret := "(amount > limit-used)=true", "14:3"
	if tc.fixed != nil {
		evidence = "used=8 limit=10 amount=5 (amount > limit-used)=true result=13"
		if tc.fixed.used == math.MaxInt32 {
			edit = allocateSumGuard
			evidence, ret = "used=2147483647 limit=2147483647 amount=1 (used+amount > limit)=false result=-2147483648", "17:2"
		}
	}
	edit.checkAllocateGoals(t, max, file, out, tc.fixed, tc.violated)
	if strings.Count(out, " ensures ") != 4 {
		t.Fatal(out)
	}
	for line := range strings.Lines(out) {
		pos, goal, ok := strings.Cut(strings.TrimSuffix(line, "\n"), ": Violated allocate.Allocate ensures ")
		if !ok {
			continue
		}
		pos = strings.TrimPrefix(pos, prefix)
		want = append(want, fmt.Sprintf("goproof %s: Violated allocate.Allocate %s %s ensures %s return allocate.go:%s", pos, goal, evidence, pos, ret))
	}
	if len(want) != len(tc.violated) {
		t.Fatalf("expected %d CLI violations, got %q", len(tc.violated), want)
	}
	return want
}

// Two real solver runs can choose different inputs. Check the plugin's
// witness independently before comparing just the goal and path with the CLI.
func checkFreeSum(t *testing.T, issue string) string {
	t.Helper()
	head, rest, _ := strings.Cut(issue, " used=")
	values, tail, _ := strings.Cut(rest, " ensures ")
	var u, l, a, r int64
	if _, err := fmt.Sscanf(values, "%d limit=%d amount=%d (amount > limit-used)=true result=%d", &u, &l, &a, &r); err != nil ||
		u < 0 || l < u || a <= l-u || r != u+a ||
		strings.HasSuffix(head, allocateUpper) && r <= l ||
		strings.HasSuffix(head, allocateLower) && r >= u ||
		strings.HasSuffix(head, allocateReject) && r == u {
		t.Fatalf("invalid rejection witness: %s", issue)
	}
	return head + " (amount > limit-used)=true ensures " + tail
}

func runCustomGCL(t *testing.T, bin, dir string, env []string, tags, linters string) ([]string, int) {
	t.Helper()
	report := filepath.Join(t.TempDir(), "issues.json")
	args := []string{"run", "-c", ".golangci.yml", "--output.json.path=" + report, "--build-tags=" + tags}
	if linters != "" {
		args = append(args, "--enable-only="+linters)
	}
	env = append(env, "GOLANGCI_LINT_CACHE="+t.TempDir())
	stdout, stderr, code := runCLI(t, bin, dir, env, append(args, ".")...)
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("custom-gcl exit %d: %v\n%s%s", code, err, stdout, stderr)
	}
	var result struct {
		Issues []struct {
			FromLinter, Text string
			Pos              token.Position
		}
	}
	if err := json.Unmarshal(data, &result); err != nil || result.Issues == nil {
		t.Fatalf("custom-gcl exit %d: invalid JSON report (%v)\n%s", code, err, data)
	}
	var issues []string
	for _, issue := range result.Issues {
		text := strings.ReplaceAll(issue.Text, dir+string(os.PathSeparator), "")
		issues = append(issues, fmt.Sprintf("%s %s: %s", issue.FromLinter, issue.Pos, text))
	}
	return issues, code
}

func matchGCL(exit int, got, want []string) bool {
	code := 0
	if len(want) > 0 {
		code = 1
	}
	slices.Sort(got)
	slices.Sort(want)
	return exit == code && slices.Equal(got, want)
}
