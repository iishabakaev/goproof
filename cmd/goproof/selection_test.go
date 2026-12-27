package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestCLISelection(t *testing.T) {
	bin := buildCLI(t)
	check := func(t *testing.T, dir, tags string, code int, want ...string) string {
		t.Helper()
		out, stderr, got := runCLI(t, bin, dir, nil, "-timeout=30s", "-tags="+tags, ".")
		if got != code || stderr != "" {
			t.Fatalf("exit %d, want %d, stderr %q\n%s", got, code, stderr, out)
		}
		for _, part := range want {
			if !strings.Contains(out, part) {
				t.Errorf("missing %q\n%s", part, out)
			}
		}
		return out
	}

	// Physical byte columns must survive both //line and the two-byte identifier.
	const source = `package p

func Plain(x int) int { return x }

//line virtual.go:100
//proof:requires я >= 0
//proof:ensures я == r
func F(я int, n int) (r int) {
	return я
}
`
	t.Run("valid", func(t *testing.T) {
		selectionZ3(t)
		dir := tempModule(t)
		writeSource(t, dir, "p.go", source)
		check(t, dir, "", 0, "p.go:6:1: p.F requires я >= 0\n",
			"p.go:7:1: Proven p.F ensures я == r\n", "summary: Proven")
	})

	t.Run("shadow", func(t *testing.T) {
		selectionZ3(t)
		dir := tempModule(t)
		writeSource(t, dir, "p.go", strings.Replace(source, "return я", "{ я := я; return я }", 1))
		check(t, dir, "", 0, "p.go:7:1: Proven p.F ensures я == r")
	})
	for _, tc := range []struct {
		name, old, replacement, diagnostic string
		code                               int
	}{
		{"requiresOnly", "//proof:ensures я == r\n", "", "6:1: Invalid p.F:", 3},
		{"empty", " я == r", "", "7:1: Invalid p.F:", 3},
		{"typo", "ensures", "enures", "7:1: Invalid p.F:", 3},
		{"detached", "func F", "\nfunc F", "7:1: Invalid:", 3},
		{"name", "== r", "== missing", "7:23: Invalid p.F: unknown name", 3},
		{"type", "== r", "== true", "7:23: Invalid p.F: expected int, got bool", 3},
		{"compound", "return я", "{ я += я; return я }", "9:7: Unknown p.F:", 2},
		{"call", "return я", "return Plain(я)", "9:9: Unknown p.F:", 2},
		{"panic", "return я", "panic(я)", "9:2: Unknown p.F:", 2},
		{"loop", "return я", "for { return я }", "9:2: Unknown p.F:", 2},
		{"uint", "n int", "n uint", "8:18: Unknown p.F:", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempModule(t)
			writeSource(t, dir, "p.go", strings.Replace(source, tc.old, tc.replacement, 1))
			selectionTool(t, dir, "go", "build", ".")
			check(t, dir, "", tc.code, "p.go:"+tc.diagnostic)
		})
	}

	t.Run("format", func(t *testing.T) {
		dir := tempModule(t)
		src := strings.Replace(source, "//line virtual.go:100", "// F returns its first argument.", 1)
		src = strings.Replace(src, "func F", "//proof:ensures r >= 0\nfunc F", 1)
		writeSource(t, dir, "p.go", src)
		verify := func(t *testing.T) {
			selectionZ3(t)
			out := check(t, dir, "", 0, "p.F requires я >= 0\n", "Proven p.F ensures я == r\n",
				"Proven p.F ensures r >= 0\n", "function p.Plain: Skipped", "summary: Proven")
			if strings.Count(out, " ensures ") != 2 {
				t.Errorf("want exactly two goals\n%s", out)
			}
		}
		t.Run("before", verify)
		selectionTool(t, dir, "gofmt", "-w", "p.go")
		selectionTool(t, dir, "go", "vet", ".")
		t.Run("after", verify)
	})

	t.Run("tags", func(t *testing.T) {
		dir := tempModule(t)
		writeSource(t, dir, "plain.go", "package p\nfunc Plain() {}\n")
		const skipped = "function p.Plain: Skipped"
		const none = "summary: NoTargets functions=1 open=0 incomplete=false"
		check(t, dir, "", 2, skipped, none)
		writeSource(t, dir, "first.go", `//go:build first

package p

//proof:ensures r == x
func First(x int) (r int) { return x }
`)
		writeSource(t, dir, "second.go", `//go:build second

package p

//proof:ensures r != x
func Second(x bool) (r bool) { return !x }
`)
		t.Run("both", func(t *testing.T) {
			selectionZ3(t)
			out := check(t, dir, "first,second", 0, `tags=["first" "second"]`, skipped,
				"first.go:5:1: Proven p.First ensures r == x\n", "second.go:5:1: Proven p.Second ensures r != x\n",
				"summary: Proven functions=3")
			if strings.Count(out, " ensures ") != 2 {
				t.Errorf("want exactly two goals\n%s", out)
			}
		})
		t.Run("first", func(t *testing.T) {
			selectionZ3(t)
			out := check(t, dir, "first", 0, `tags=["first"]`, skipped,
				"first.go:5:1: Proven p.First ensures r == x\n", "summary: Proven functions=2")
			if strings.Count(out, " ensures ") != 1 || strings.Contains(out, "second.go") || strings.Contains(out, "p.Second") {
				t.Errorf("want only First as a goal\n%s", out)
			}
		})
		out := check(t, dir, "", 2, "tags=[]", skipped, none)
		if strings.Contains(out, " ensures ") || strings.Contains(out, "first.go") || strings.Contains(out, "second.go") {
			t.Errorf("tagged files must be excluded\n%s", out)
		}
	})
}

func selectionTool(t *testing.T, dir, tool string, args ...string) {
	t.Helper()
	cmd := exec.Command(tool, args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, out)
	}
}

func selectionZ3(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
}
