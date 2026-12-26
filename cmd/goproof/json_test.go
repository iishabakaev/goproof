package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/report"
)

func decodeReport(t *testing.T, out string) report.Document {
	t.Helper()
	var d report.Document
	if err := json.Unmarshal([]byte(out), &d); err != nil || !strings.HasSuffix(out, "\n") || d.Schema != 1 {
		t.Fatalf("invalid report: %v\n%s", err, out)
	}
	return d
}

func TestJSONOutcomes(t *testing.T) {
	bin := buildCLI(t)
	const same = "//proof:ensures r == x\nfunc F(x int)(r int){return x}"
	for _, tc := range []struct {
		name, src, timeout string
		status             report.Status
		code               int
		incomplete         bool
	}{
		{"empty", "func F(){}", "1s", report.NoTargets, 2, false},
		{"unsupported", "//proof:ensures true\nfunc F(x int)(r int){return x/2}", "1s", report.Unknown, 2, false},
		{"invalid", "//proof:ensures nope\nfunc F(x int)(r int){return x}", "1s", report.Invalid, 3, false},
		{"timeout", same, "0", report.Unknown, 2, true},
		{"missing solver", same, "30s", report.Error, 3, true},
		{"bad package", "var X = nope", "1s", report.Error, 3, true},
		{"no go", same, "1s", report.Error, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tempModule(t)
			writeSource(t, dir, "p.go", "package p\n"+tc.src+"\n")
			path := filepath.Join(runtime.GOROOT(), "bin")
			if tc.name == "no go" {
				path = t.TempDir()
			}
			out, stderr, code := runCLI(t, bin, dir, []string{"PATH=" + path}, "-json", "-timeout="+tc.timeout)
			d := decodeReport(t, out)
			if code != tc.code || stderr != "" || d.Status != tc.status || d.Incomplete != tc.incomplete || d.Solver.Version != nil {
				t.Fatalf("exit %d stderr %q\n%s", code, stderr, out)
			}
			switch tc.name {
			case "no go":
				if len(d.Diagnostics) == 0 || d.Build.Cgo != nil || d.Build.IntBits != nil || d.Packages == nil || len(d.Packages) != 0 {
					t.Fatal(out)
				}
			case "bad package":
				if len(d.Packages[0].Diagnostics) == 0 || !strings.Contains(out, "nope") {
					t.Fatal(out)
				}
			case "empty":
				if d.Counts.Skipped != 1 || d.Counts.Goals != 0 {
					t.Fatal(out)
				}
			default:
				if len(d.Packages[0].Functions[0].Diagnostics) == 0 {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestJSONWriteFailure(t *testing.T) {
	t.Chdir(tempModule(t))
	writeSource(t, ".", "p.go", "package p\nfunc F(){}")
	var stderr strings.Builder
	r, w := io.Pipe()
	r.CloseWithError(errors.New("write failed"))
	if code := run([]string{"-json"}, w, &stderr); code != 3 || !strings.Contains(stderr.String(), "write failed") {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
}

func TestJSONSolverQueries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell wrapper")
	}
	z3, err := exec.LookPath("z3")
	if errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	if err != nil {
		t.Fatal(err)
	}
	bin, dir, tools := buildCLI(t), tempModule(t), t.TempDir()
	src, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "allocate.go", string(src))
	if err := os.WriteFile(filepath.Join(tools, "z3"), []byte("#!/bin/sh\necho query >> \"$LOG\"\nexec \"$REAL_Z3\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	queries := func(name string, args ...string) (string, int) {
		log := filepath.Join(tools, name)
		env := []string{"GOOS=linux", "GOARCH=amd64", "REAL_Z3=" + z3, "LOG=" + log, "PATH=" + tools + ":" + os.Getenv("PATH")}
		out, stderr, code := runCLI(t, bin, dir, env, args...)
		if code != 0 || stderr != "" {
			t.Fatalf("exit %d: %s\n%s", code, stderr, out)
		}
		data, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return out, strings.Count(string(data), "query")
	}
	_, textCount := queries("text")
	out, jsonCount := queries("json", "-json")
	t.Logf("Z3 queries: text=%d json=%d", textCount, jsonCount)
	d := decodeReport(t, out)
	f := d.Packages[0].Functions[0]
	if textCount == 0 || textCount != jsonCount || d.Solver.Version == nil || d.Status != report.Proven || len(f.Requires) != 3 || len(f.Goals) != 4 || d.Counts.ByStatus[report.Proven] != 4 {
		t.Fatal(out)
	}
	for line := 5; line <= 11; line++ {
		var pos report.JSONPosition
		if line < 8 {
			pos = f.Requires[line-5].Pos
		} else {
			pos = f.Goals[line-8].Pos
		}
		if pos != (report.JSONPosition{File: "allocate.go", Line: line, Byte: 1}) {
			t.Fatal(out)
		}
	}
}

func TestJSONWitness(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	bin, dir := buildCLI(t), tempModule(t)
	writeSource(t, dir, "p.go", `package p
//proof:ensures r == x + 1
func Inc(x int) (r int) { return x + 1 }
//proof:requires z
//proof:ensures r == z
func Flip(z, a bool) (r bool) {
 if z { return false }
 return a
}
//proof:ensures true
func U(x int)(r int){return x/2}
func Plain(){}
`)
	out, stderr, code := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=amd64"}, "-json")
	d := decodeReport(t, out)
	c := d.Counts
	if code != 1 || stderr != "" || d.Status != report.Violated || c.Functions != 4 || c.Annotated != 3 || c.Skipped != 1 || c.Goals != 3 || c.Open != 1 || c.ByStatus[report.Violated] != 2 || c.ByStatus[report.Unknown] != 1 {
		t.Fatal(out, stderr)
	}
	fs := d.Packages[0].Functions
	w := fs[0].Goals[0].Witnesses[0]
	if w.Inputs[0].Value != "9223372036854775807" || w.Result != "-9223372036854775808" || w.Branches == nil {
		t.Fatal(out)
	}
	g := fs[1].Goals[0]
	w = g.Witnesses[0]
	if g.Pos.Line != 5 || g.Pos.Byte != 1 || w.ReturnPos.Line != 7 || w.ReturnPos.Byte != 9 || w.Inputs[0].Name != "z" || w.Inputs[0].Value != true || w.Inputs[1].Name != "a" || w.Result != false || !w.Branches[0].Taken || w.Branches[0].Expr != "z" || w.Branches[0].Pos.Byte != 5 {
		t.Fatal(out)
	}
}
