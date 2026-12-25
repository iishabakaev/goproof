package main

import (
	"errors"
	"os/exec"
	"strings"
	"testing"
)

func TestCLISemanticsZ3(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	bin := buildCLI(t)
	const branch = `//proof:ensures r >= 0
func Check(x int) (r int) {
	if x < 0 { return -1 }
	return x
}
`
	for _, target := range []struct {
		arch, bits, maxInt, minInt string
	}{
		{"386", "32", "2147483647", "-2147483648"},
		{"amd64", "64", "9223372036854775807", "-9223372036854775808"},
	} {
		for _, tc := range []struct {
			name, source string
			code         int
			want         []string
		}{
			{"flip", `//proof:ensures r != x
func Flip(x bool) (r bool) { return !x }
`, 0, []string{"Proven p.Flip ensures r != x"}},
			{"identity", `//proof:ensures r != x
func Flip(x bool) (r bool) { return x }
`, 1, []string{"Violated p.Flip ensures r != x"}},
			{"exactContract", `//proof:ensures r == x + 1
func Inc(x int) (r int) { return x + 1 }
`, 1, []string{"Violated p.Inc ensures r == x + 1", "x=" + target.maxInt + "\n", "r=" + target.minInt + "\n"}},
			{"wrappedBody", "//proof:requires x == " + target.maxInt + `
//proof:ensures r <= x
func Inc(x int) (r int) { return x + 1 }
`, 0, []string{"Proven p.Inc ensures r <= x"}},
			{"unreachable", "//proof:requires x >= 0\n" + branch,
				0, []string{"Proven p.Check ensures r >= 0"}},
			{"reachable", branch,
				1, []string{"Violated p.Check ensures r >= 0", "x < 0: true", "r=-1\n"}},
			{"contradictoryRequires", `//proof:requires x >= 0
//proof:requires x < 0
//proof:ensures r == x
func Same(x int) (r int) { return x }
`, 3, []string{"Invalid p.Same ensures r == x"}},
			{"contradictoryEnsures", `//proof:ensures x >= 0
//proof:ensures x < 0
func Same(x int) (r int) { return x }
`, 1, []string{"Violated p.Same ensures x >= 0", "Violated p.Same ensures x < 0"}},
		} {
			t.Run(target.arch+"/"+tc.name, func(t *testing.T) {
				dir := tempModule(t)
				writeSource(t, dir, "p.go", "package p\n\n"+tc.source)
				env := []string{"GOOS=linux", "GOARCH=" + target.arch}
				out, stderr, code := runCLI(t, bin, dir, env, "-timeout=30s", ".")
				if code != tc.code || stderr != "" {
					t.Fatalf("exit %d, want %d, stderr %q\n%s", code, tc.code, stderr, out)
				}
				for _, part := range append(tc.want, "GOARCH="+target.arch+" int="+target.bits) {
					if !strings.Contains(out, part) {
						t.Errorf("missing %q\n%s", part, out)
					}
				}
			})
		}
	}
}
