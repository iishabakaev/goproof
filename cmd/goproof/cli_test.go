package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Build once on the host, then vary target settings on each invocation.
// Example:
//
//	bin := buildCLI(t)
//	dir := tempModule(t)
//	writeSource(t, dir, "p.go", source)
//	out, stderr, code := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=386"}, "-tags=demo", ".")
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "goproof.exe")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	return bin
}

func tempModule(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeSource(t, dir, "go.mod", "module example.org/test\n\ngo 1.26.0\n")
	return dir
}

func writeSource(t *testing.T, dir, name, source string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
}

// env overrides the isolated module defaults, including PATH for missing-Z3 tests.
func runCLI(t *testing.T, bin, dir string, env []string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	cmd.Env = append(cmd.Env, env...)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() < 0 {
			t.Fatalf("run CLI: %v\n%s", err, errOut.String())
		}
	}
	return out.String(), errOut.String(), cmd.ProcessState.ExitCode()
}
