//go:build unix

package analyzer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAnalyzerProofReuse(t *testing.T) {
	real, err := exec.LookPath("z3")
	if err != nil {
		t.Skip("requires real Z3")
	}
	dir := t.TempDir()
	t.Setenv("REAL_Z3", real)
	t.Setenv("LOG", filepath.Join(dir, "calls"))
	t.Setenv("PATH", dir)
	install := func(extra string) {
		t.Helper()
		script := "#!/bin/sh\nprintf x >>\"$LOG\"\n" + extra + "\nexec \"$REAL_Z3\" \"$@\"\n"
		file := filepath.Join(dir, "new")
		if err := os.WriteFile(file, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(file, filepath.Join(dir, "z3")); err != nil {
			t.Fatal(err)
		}
	}
	calls := func(want int) {
		t.Helper()
		data, err := os.ReadFile(os.Getenv("LOG"))
		if err != nil || len(data) != want {
			t.Fatalf("Z3 starts: got %d, want %d (%v)", len(data), want, err)
		}
	}
	install("")
	const pkg = "package p\n"
	g := strings.Replace(identity, "func F", "func G", 1)
	a := New(10*time.Second, nil)
	check(t, a, pkg+identity+g)
	calls(1)
	check(t, a, pkg+"func Plain() {}\n"+g+identity)
	calls(1)

	// A changed body needs a new proof. A failed proof at another position
	// needs its own replay and must report the new source location.
	bad := strings.Replace(g, "return x", "return !x", 1)
	check(t, a, pkg+identity+bad, "p.go:4:1: Violated p.G")
	check(t, a, pkg+bad+identity, "p.go:2:1: Violated p.G")
	calls(3)
	check(t, a, pkg+strings.Replace(g, "==", "!=", 1), "p.go:2:1: Violated p.G")
	check(t, a, pkg+"//proof:requires false\n"+g, "p.go:2:1: Invalid p.G")
	calls(5)
	check(t, a, pkg+strings.Replace(g, "ensures", "enures", 1), "p.go:2:1: Invalid p.G")
	check(t, a, pkg+g)
	calls(5)
	check(t, New(10*time.Second, nil), pkg+g)
	calls(6)

	// Same path and version, different executable. Neither a late failure
	// nor a missing solver may be masked by a previously successful check.
	install("printf 'failed\\r\\nwhile solving\\n' >&2")
	for range 2 {
		check(t, a, pkg+identity, "p.go:3:1: Error p.F: solver shutdown: z3: unexpected stderr: failed while solving")
	}
	calls(8)
	install("")
	check(t, a, pkg+identity)
	calls(9)
	t.Setenv("PATH", t.TempDir())
	check(t, a, pkg+identity, "p.go:3:1: Error p.F: preconditions: z3:")
}
