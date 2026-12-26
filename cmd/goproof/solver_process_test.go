//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// go test ./cmd/goproof -run '^TestCLISolverProcess$' -count=1 -timeout=90s
func TestCLISolverProcess(t *testing.T) {
	real, err := exec.LookPath("z3")
	if err != nil {
		t.Skip("requires real Z3")
	}
	bin := buildCLI(t)
	const checked = `//proof:ensures r == x
func Checked(x bool) (r bool) { return x }
`
	const mixed = `//proof:requires x
//proof:ensures r != x
func Defect(x bool) (r bool) {
	if x { return x }
	return false
}
` + checked
	const timeout = "Unknown(timeout) p.Checked ensures r == x (open)"
	for _, tc := range []struct {
		name, source, mode string
		calls, code        int
		goal, summary      string
	}{
		{"deadline", checked, "hold", 1, 2, timeout, "Unknown"},
		{"stable", checked, "stable", 3, 0, "Proven p.Checked ensures r == x", "Proven"},
		{"coverage", checked, "coverage", 2, 3, "coverage: expected version", "Error"},
		{"violation", checked, "violation", 3, 3, "violation: expected version", "Error"},
		{"mixed timeout", mixed, "hold", 5, 1, timeout, "Violated"},
		{"mixed protocol", mixed, "bad", 5, 3, "preconditions: z3: invalid status", "Error"},
		{"no targets", "func F() {}", "bad", 0, 2, "Skipped", "NoTargets"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempModule(t)
			writeSource(t, dir, "p.go", "package p\n"+tc.source)
			writeSource(t, dir, "calls", "")
			if err := os.WriteFile(filepath.Join(dir, "z3"), []byte(processSolver), 0700); err != nil {
				t.Fatal(err)
			}
			env := []string{"PATH=" + dir + ":" + os.Getenv("PATH"), "REAL_Z3=" + real, "MODE=" + tc.mode}
			if tc.source == mixed {
				env = append(env, "MIXED=1")
			} else {
				env = append(env, "MIXED=0")
			}
			out, code := solverCLI(t, bin, dir, env, tc.mode == "hold")
			calls, err := os.ReadFile(filepath.Join(dir, "calls"))
			if err != nil || len(calls) != tc.calls || code != tc.code {
				t.Fatalf("calls %d, want %d (%v), exit %d, want %d\n%s", len(calls), tc.calls, err, code, tc.code, out)
			}
			requireFailureText(t, out, tc.goal, "summary: "+tc.summary)
			if tc.mode == "hold" {
				requireFailureText(t, out, "open=1 incomplete=true")
			}
			if code == 3 {
				requireFailureText(t, out, "Error p.Checked ensures r == x", "incomplete=true")
			}
			if tc.mode == "coverage" || tc.mode == "violation" {
				requireFailureText(t, out, `expected version "5.4.1"`, `got version "5.5.0"`)
			}
			if tc.source == mixed {
				requireFailureText(t, out, "function p.Defect: Violated", "p.go:5:9: Violated p.Defect", "p.go:3:1: r != x\n    x=true\n    x: true\n    r=true")
			}
		})
	}
}

// Defect uses four real queries (preconditions, coverage and two paths).
// For version tests replace only the first line of each real response.
const processSolver = `#!/bin/sh
set -eu
printf x >>calls
n=$(wc -c <calls)
if [ "$MIXED" = 1 ] && [ "$n" -le 4 ]; then exec "$REAL_Z3" "$@"; fi
case "$MODE" in
hold)
    /bin/sh -c 'echo $$ >started; exec sleep 120'
    exit 1 ;;
bad)
    echo '(:version "5.4.1")'
    echo garbled
    cat >/dev/null
    exit ;;
esac
version=5.4.1
if { [ "$MODE" = coverage ] && [ "$n" -eq 2 ]; } ||
   { [ "$MODE" = violation ] && [ "$n" -eq 3 ]; }; then version=5.5.0; fi
"$REAL_Z3" "$@" | {
    read -r header
    echo "(:version \"$version\")"
    cat
}
`

func solverCLI(t *testing.T, bin, dir string, env []string, hold bool) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, "-timeout=2s", ".")
	cmd.Dir = dir
	cmd.Env = append(append(cmd.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0"), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	// SIGKILL releases the inherited pipes only after the CLI has returned,
	// or on failure, including when a wrapper is still waiting for Z3.
	defer func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	var child int
	if hold {
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for child == 0 {
			select {
			case <-timer.C:
				t.Fatal("no descendant after package load")
			case <-done:
				t.Fatalf("CLI exited before observing descendant\n%s%s", out.String(), stderr.String())
			case <-tick.C:
				data, _ := os.ReadFile(filepath.Join(dir, "started"))
				child, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
		}
		// Exclude package loading from the deadline regression check.
		timer.Reset(5 * time.Second)
	}
	select {
	case <-timer.C:
		t.Fatalf("CLI blocked (descendant %d)", child)
	case <-done:
	}
	if hold && syscall.Kill(child, 0) != nil {
		t.Fatal("descendant exited before release")
	}
	if stderr.Len() != 0 {
		t.Fatal(stderr.String())
	}
	return out.String(), cmd.ProcessState.ExitCode()
}
