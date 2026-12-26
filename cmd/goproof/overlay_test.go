package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIOverlay(t *testing.T) {
	selectionZ3(t)
	bin := buildCLI(t)
	dir := tempModule(t)
	readExample := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("../../examples/allocate", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	source := readExample("allocate.go")
	writeSource(t, dir, "allocate.go", source)
	writeSource(t, dir, "allocate_test.go", readExample("allocate_test.go"))
	file := filepath.Join(dir, "allocate.go")
	bad := strings.Replace(source, allocateAlwaysSum.before, allocateAlwaysSum.after, 1)
	contract := strings.Replace(source, "//proof:ensures "+allocateUpper, "//proof:ensures false", 1)
	if contract == source || bad == source {
		t.Fatal("missing Allocate directive or refusal return")
	}

	overlay := func(name, replacement string) {
		t.Helper()
		writeSource(t, dir, name+".txt", replacement)
		data, err := json.Marshal(map[string]map[string]string{
			"Replace": {file: filepath.Join(dir, name+".txt")},
		})
		if err != nil {
			t.Fatal(err)
		}
		writeSource(t, dir, name+".json", string(data))
	}
	overlay("body", bad)
	overlay("with space", bad)
	overlay("contract", contract)

	check := func(name, flags string, wantGo, want int) {
		t.Run(name, func(t *testing.T) {
			env := []string{"GOENV=off", "GOFLAGS=" + flags}
			// Run the example on the host before selecting a CLI target.
			out, stderr, code := runCLI(t, "go", dir, env, "test", "-count=1", ".")
			if wantGo == 1 {
				if code != 1 || !strings.Contains(out, "Allocate(8, 10, 5) = 13, want 8") {
					t.Fatalf("expected refusal failure, go test exit %d\n%s%s", code, out, stderr)
				}
			} else if code != 0 {
				t.Fatalf("go test exit %d\n%s%s", code, out, stderr)
			}

			for arch, maxInt := range map[string]int64{"386": math.MaxInt32, "amd64": math.MaxInt64} {
				t.Run(arch, func(t *testing.T) {
					target := append(env, "GOOS=linux", "GOARCH="+arch)
					out, stderr, code := runCLI(t, bin, dir, target, ".")
					if code != want || stderr != "" || !strings.Contains(out, "GOOS=linux GOARCH="+arch+" ") {
						t.Fatalf("exit %d, want %d, stderr %q\n%s", code, want, stderr, out)
					}
					if flags != "" {
						if !strings.Contains(out, "summary: Error ") || !strings.Contains(out, "incomplete=true") ||
							strings.Contains(out, "Proven") {
							t.Fatalf("unexpected overlay report\n%s", out)
						}
						for line := range strings.SplitSeq(out, "\n") {
							if strings.HasPrefix(line, "Error: ") && strings.Contains(line, "overlay") {
								return
							}
						}
						t.Fatalf("missing overlay error\n%s", out)
					}
					if strings.Count(out, " allocate.Allocate requires ") != 3 ||
						strings.Count(out, " allocate.Allocate ensures ") != 4 ||
						!strings.Contains(out, "incomplete=false") {
						t.Fatalf("unexpected Allocate report\n%s", out)
					}
					if want == 1 {
						allocateAlwaysSum.checkAllocateGoals(t, maxInt, file, out, nil, []string{allocateUpper, allocateLower, allocateReject})
					} else {
						allocateEdit{}.checkAllocateGoals(t, maxInt, file, out, nil, nil)
					}
				})
			}
		})
	}
	check("original", "", 0, 0)
	check("body", "-overlay=body.json", 1, 3)
	check("space", "'-overlay=with space.json'", 1, 3)
	check("contract", "-overlay=contract.json", 0, 3)
	writeSource(t, dir, "allocate.go", bad)
	check("disk", "", 1, 1)
	writeSource(t, dir, "allocate.go", source)
	check("restored", "", 0, 0)
}
