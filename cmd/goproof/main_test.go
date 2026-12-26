package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/solver"
)

func TestHelp(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, arg := range []string{"-h", "--help"} {
		var out, errOut strings.Builder
		code := run([]string{arg}, &out, &errOut)
		if code != 0 || errOut.Len() != 0 {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", arg, code, out.String(), errOut.String())
		}
		for _, want := range []string{"package-pattern", "goproof ./...", "-timeout", "per function", "-tags", "-json", "GOARCH"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: missing %q in %q", arg, want, out.String())
			}
		}
	}
}

func TestVersion(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	var out, errOut strings.Builder
	suffix := ""
	if solver.BundledVersion != "" {
		suffix = " (" + solver.Description() + ")"
	}
	if code := run([]string{"-version"}, &out, &errOut); code != 0 || errOut.Len() != 0 ||
		!strings.HasPrefix(out.String(), "goproof ") || !strings.HasSuffix(out.String(), suffix+"\n") ||
		len(strings.Fields(strings.TrimSuffix(out.String(), suffix+"\n"))) != 2 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	for _, arg := range []string{"-json", "./..."} {
		out.Reset()
		errOut.Reset()
		if code := run([]string{"-version", arg}, &out, &errOut); code != 3 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", arg, code, out.String(), errOut.String())
		}
	}
}

func TestBadFlags(t *testing.T) {
	for _, arg := range []string{"-unknown", "-timeout=slow", "-timeout=-1s"} {
		var out, errOut strings.Builder
		code := run([]string{arg}, &out, &errOut)
		if code != 3 || out.Len() != 0 || errOut.Len() == 0 {
			t.Fatalf("%s: exit %d, stdout %q, stderr %q", arg, code, out.String(), errOut.String())
		}
	}
}

func TestCLI(t *testing.T) {
	bin := buildCLI(t)
	dir := tempModule(t)
	writeSource(t, dir, "p.go", "package p\nfunc Plain() {}\n")
	writeSource(t, dir, "checks_linux_386.go", `//go:build demo && extra

package p

//proof:ensures r == x
func First(x int) (r int) { return x }

//proof:ensures r == x
func Second(x int) (r int) { return x }
`)
	target := []string{"GOOS=linux", "GOARCH=386"}
	goOnly := "PATH=" + filepath.Join(runtime.GOROOT(), "bin")
	noSolver := append(target, goOnly)
	check := func(t *testing.T, env []string, timeout string, code int, want ...string) string {
		t.Helper()
		out, stderr, got := runCLI(t, bin, dir, env, "-tags=extra,demo", "-timeout="+timeout, "./...")
		if got != code || stderr != "" {
			t.Fatalf("exit %d, want %d, stderr %q\n%s", got, code, stderr, out)
		}
		rest := out
		for _, part := range want {
			var ok bool
			if _, rest, ok = strings.Cut(rest, part); !ok {
				t.Fatalf("missing or out of order %q\n%s", part, out)
			}
		}
		return out
	}

	check(t, noSolver, "7s", 3, "Error p.First", "z3", "Error p.Second", "summary: Error")
	check(t, noSolver, "0", 2, "budget/function=0s", "Unknown(timeout) p.First", "Unknown(timeout) p.Second", "summary: Unknown")
	check(t, []string{"GOOS=linux", "GOARCH=amd64", goOnly}, "7s", 2,
		"GOARCH=amd64 int=64", "version=unavailable", "function p.Plain: Skipped", "summary: NoTargets")

	t.Run("Z3", func(t *testing.T) {
		if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
			t.Skip("requires real Z3")
		}
		for range 2 {
			out := check(t, target, "30s", 0, "GoProof=", " Go=go", "GOOS=linux GOARCH=386 int=32 cgo=false",
				`tags=["demo" "extra"] patterns=["./..."]`, "solver=z3 version=", `parameters=["-in" "-smt2"] budget/function=30s`,
				"Proven p.First ensures", "Proven p.Second ensures", "summary: Proven")
			if strings.Contains(out, "=unavailable") {
				t.Fatalf("missing version in report\n%s", out)
			}
		}
		writeSource(t, dir, "other.go", "package p\n//proof:ensures r == 1\nfunc Other() (r int) { return 0 }\n")
		check(t, target, "25s", 1, "budget/function=25s", "Proven p.First ensures", "Proven p.Second ensures",
			"Violated p.Other ensures", "summary: Violated")
	})
}
