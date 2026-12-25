package main

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	allocateUpper  = "result <= limit"
	allocateLower  = "result >= used"
	allocateAccept = "amount > limit-used || result == used+amount"
	allocateReject = "amount <= limit-used || result == used"
)

type allocateInput struct{ used, limit, amount int64 }

type allocateEdit struct{ before, after string }

var (
	allocateGoals      = []string{allocateUpper, allocateLower, allocateAccept, allocateReject}
	allocateAlwaysUsed = allocateEdit{"return used + amount", "return used"}
	allocateAlwaysSum  = allocateEdit{"\t\treturn used", "\t\treturn used + amount"}
	allocateSumGuard   = allocateEdit{"if amount > limit-used", "if used+amount > limit"}
)

func TestCLIAllocate(t *testing.T) {
	testAllocate(t, "")
}

// The analyzer integration test runs the same cases with both analysis drivers.
func testAllocate(t *testing.T, vettool string) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	bin := buildCLI(t)
	for _, target := range []struct {
		arch string
		bits int
		max  int64
	}{
		{"386", 32, math.MaxInt32},
		{"amd64", 64, math.MaxInt64},
	} {
		t.Run(target.arch, func(t *testing.T) {
			t.Setenv("GOOS", "linux")
			t.Setenv("GOARCH", target.arch)
			t.Setenv("CGO_ENABLED", "0")
			t.Setenv("GOFLAGS", "")
			dir := tempModule(t)
			file := filepath.Join(dir, "allocate.go")
			check := func(name string, edit allocateEdit, fixed *allocateInput, violated ...string) {
				t.Run(name, func(t *testing.T) {
					source := string(data)
					if edit.before != "" {
						source = strings.Replace(source, edit.before, edit.after, 1)
						if source == string(data) {
							t.Fatalf("missing %q in Allocate", edit.before)
						}
					}
					requires := []string{"used >= 0", "limit >= used", "amount >= 0"}
					if fixed != nil {
						// Keep the physical positions of the goals and returns unchanged.
						for i, value := range []int64{fixed.used, fixed.limit, fixed.amount} {
							old := requires[i]
							param, _, _ := strings.Cut(old, " ")
							requires[i] += fmt.Sprintf(" && %s == %d", param, value)
							source = strings.Replace(source, "//proof:requires "+old, "//proof:requires "+requires[i], 1)
						}
					}
					if vettool != "" {
						source = allocateWants(source, violated)
					}
					writeSource(t, dir, "allocate.go", source)
					out, stderr, code := runCLI(t, bin, dir, nil, "./...")
					want, status := 0, "Proven"
					if len(violated) > 0 {
						want, status = 1, "Violated"
					}
					if code != want || stderr != "" {
						t.Fatalf("exit %d, want %d, stderr %q\n%s", code, want, stderr, out)
					}
					if !strings.Contains(out, fmt.Sprintf("GOOS=linux GOARCH=%s int=%d ", target.arch, target.bits)) ||
						!strings.Contains(out, "summary: "+status+" functions=1 open=0 incomplete=false") ||
						strings.Count(out, " allocate.Allocate requires ") != 3 ||
						strings.Count(out, " allocate.Allocate ensures ") != 4 ||
						strings.Count(out, ": Violated allocate.Allocate\n") != len(violated) {
						t.Fatalf("unexpected Allocate report\n%s", out)
					}
					for i, expr := range requires {
						line := fmt.Sprintf("%s:%d:1: allocate.Allocate requires %s\n", file, 5+i, expr)
						if !strings.Contains(out, line) {
							t.Fatalf("missing %q\n%s", line, out)
						}
					}
					edit.checkAllocateGoals(t, target.max, file, out, fixed, violated)
					if vettool != "" {
						edit.checkDrivers(t, vettool, dir, target.max, fixed, violated)
					}
				})
			}

			original := allocateEdit{}
			check("original", original, nil)
			check("alwaysUsed", allocateAlwaysUsed, nil, allocateAccept)
			check("restoredAfterUsed", original, nil)
			check("alwaysSum", allocateAlwaysSum, nil, allocateUpper, allocateLower, allocateReject)
			check("restoredAfterSum", original, nil)
			check("sumGuard", allocateSumGuard, nil, allocateLower, allocateReject)
			check("restoredAfterGuard", original, nil)

			check("exactFit", allocateAlwaysUsed, &allocateInput{8, 10, 2}, allocateAccept)
			check("refusal", allocateAlwaysSum, &allocateInput{8, 10, 5}, allocateUpper, allocateReject)
			check("maxInt", allocateSumGuard, &allocateInput{target.max, target.max, 1}, allocateLower, allocateReject)
			if target.bits == 64 { // On 386 this is the maxInt case above.
				check("maxInt32", allocateSumGuard, &allocateInput{math.MaxInt32, math.MaxInt32, 1})
			}
			check("restored", original, nil)
		})
	}
}

func (edit allocateEdit) checkAllocateGoals(t *testing.T, max int64, file, out string, fixed *allocateInput, violated []string) {
	t.Helper()
	for i, goal := range allocateGoals {
		pos := fmt.Sprintf("%s:%d:1", file, 8+i)
		outcome := "Proven"
		if slices.Contains(violated, goal) {
			outcome = "Violated"
		}
		header := fmt.Sprintf("%s: %s allocate.Allocate ensures %s\n", pos, outcome, goal)
		_, rest, ok := strings.Cut(out, header)
		if !ok {
			t.Fatalf("missing %q\n%s", header, out)
		}
		if outcome == "Violated" {
			edit.checkAllocateWitness(t, max, file, pos, goal, rest, fixed)
		}
	}
}

func (edit allocateEdit) checkAllocateWitness(t *testing.T, max int64, file, pos, goal, rest string, fixed *allocateInput) {
	t.Helper()
	var in allocateInput
	_, inputs, ok := strings.Cut(rest, "    used=")
	if !ok {
		t.Fatalf("missing inputs for %s\n%s", goal, rest)
	}
	if _, err := fmt.Sscanf(inputs, "%d limit=%d amount=%d", &in.used, &in.limit, &in.amount); err != nil {
		t.Fatalf("invalid inputs for %s: %v\n%s", goal, err, rest)
	}
	guard, taken, ret, result := edit.replay(t, max, goal, in, fixed)
	want := fmt.Sprintf("  %s:%s: Violated allocate.Allocate\n    %s: %s\n    used=%d limit=%d amount=%d\n    %s: %t\n    result=%d\n",
		file, ret, pos, goal, in.used, in.limit, in.amount, guard, taken, result)
	if !strings.HasPrefix(rest, want) {
		t.Fatalf("want witness\n%s\ngot\n%s", want, rest)
	}
}

func (edit allocateEdit) replay(t *testing.T, max int64, goal string, in allocateInput, fixed *allocateInput) (guard string, taken bool, ret string, result int64) {
	t.Helper()
	u, l, a := in.used, in.limit, in.amount
	if u < 0 || l < u || l > max || a < 0 || a > max || fixed != nil && in != *fixed {
		t.Fatalf("inputs %+v outside requires for %s (fixed %v)", in, goal, fixed)
	}

	// Replay the edited body at target width, including overflow before comparison.
	sum := u + a
	if max == math.MaxInt32 {
		sum = int64(int32(sum))
	}
	guard, taken = "amount > limit-used", a > l-u
	if edit == allocateSumGuard {
		guard, taken = "used+amount > limit", sum > l
	}
	ret, result = "17:2", sum
	if taken {
		ret, result = "14:3", u
	}
	if edit == allocateAlwaysUsed {
		result = u
	} else if edit == allocateAlwaysSum {
		result = sum
	}
	// The contract sum is evaluated only when it fits, so int64 is exact.
	holds := map[string]bool{
		allocateUpper:  result <= l,
		allocateLower:  result >= u,
		allocateAccept: a > l-u || result == u+a,
		allocateReject: a <= l-u || result == u,
	}
	if holds[goal] {
		t.Fatalf("witness %+v -> %d satisfies %s", in, result, goal)
	}
	return guard, taken, ret, result
}
