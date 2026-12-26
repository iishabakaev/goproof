package goproof_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func ExampleCheck() {
	doc, err := goproof.Check(context.Background(), goproof.Config{}, "./examples/allocate")
	if err != nil {
		fmt.Println(err)
		return
	}
	if !doc.Proven() {
		fmt.Println("Check failed:", doc.Status)
		return
	}
	fmt.Println("Goals proven:", doc.Counts.Goals)
}

func requireSolver(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
}

func TestCheckAllocate(t *testing.T) {
	requireSolver(t)
	doc, err := goproof.Check(t.Context(), goproof.Config{}, "./examples/allocate")
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Proven() || doc.Schema != report.SchemaVersion || doc.Counts.Goals != 4 ||
		doc.Solver.Budget != "30s" || doc.Solver.Version == nil || doc.GoProof == "" ||
		len(doc.Packages) != 1 || len(doc.Packages[0].Functions) != 1 {
		t.Fatalf("unexpected report: %+v", doc)
	}
	fn := doc.Packages[0].Functions[0]
	if fn.Name != "Allocate" || len(fn.Requires) != 3 || len(fn.Goals) != 4 {
		t.Fatalf("unexpected function: %+v", fn)
	}
	for i, g := range fn.Goals {
		if g.Status != report.Proven || g.Pos.Line != 8+i || g.Pos.Byte != 1 {
			t.Errorf("goal %d: %+v", i, g)
		}
	}
}

func module(t *testing.T, src string) goproof.Config {
	t.Helper()
	dir := t.TempDir()
	for file, body := range map[string]string{
		"go.mod":  "module example.org/demo\n\ngo 1.26.0\n",
		"demo.go": src,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return goproof.Config{
		Dir: dir,
		Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0"),
	}
}

func TestCheckTarget(t *testing.T) {
	requireSolver(t)
	cfg := module(t, `package demo
func Plain() {}
`)
	src := `//go:build checked

package demo

//proof:requires x == 2147483647
//proof:ensures r > x
func Next(x int) (r int) {
	if x > 0 {
		return x + 1
	}
	return 0
}
`
	if err := os.WriteFile(filepath.Join(cfg.Dir, "next.go"), []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	doc, err := goproof.Check(t.Context(), cfg)
	if err != nil || doc.Status != report.NoTargets || doc.Proven() || doc.Counts.Skipped != 1 {
		t.Fatalf("without tags: %+v, %v", doc, err)
	}
	cfg.Tags = []string{"checked"}
	cfg.Timeout = time.Minute
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			target := cfg
			target.Env = append(slices.Clone(cfg.Env), "GOOS=linux", "GOARCH="+arch)
			doc, err := goproof.Check(t.Context(), target)
			if err != nil || doc.Counts.Goals != 1 || doc.Counts.Skipped != 1 || doc.Incomplete ||
				doc.Solver.Budget != "1m0s" || doc.Build.GOARCH == nil || *doc.Build.GOARCH != arch ||
				!slices.Equal(doc.Build.Patterns, []string{"."}) || !slices.Equal(doc.Build.Tags, cfg.Tags) {
				t.Fatalf("target %s: %+v, %v", arch, doc, err)
			}
			if arch == "amd64" {
				if !doc.Proven() {
					t.Fatal(doc)
				}
				return
			}
			if doc.Proven() || doc.Status != report.Violated {
				t.Fatal(doc)
			}
			g := doc.Packages[0].Functions[1].Goals[0]
			if len(g.Witnesses) != 1 || g.Pos != (report.Position{File: "next.go", Line: 6, Byte: 1}) {
				t.Fatal(g)
			}
			w := g.Witnesses[0]
			if len(w.Inputs) != 1 || w.Inputs[0].Name != "x" || w.Inputs[0].Value != "2147483647" ||
				len(w.Branches) != 1 || !w.Branches[0].Taken || w.Branches[0].Expr != "x > 0" ||
				w.Result != "-2147483648" || w.ReturnPos != (report.Position{File: "next.go", Line: 9, Byte: 3}) {
				t.Fatalf("unexpected counterexample: %+v", w)
			}
		})
	}
}

func TestCheckFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want report.Status
	}{
		{"build", "package demo\nvar _ = missing", report.Error},
		{"missingZ3", "package demo\n//proof:ensures r\nfunc F()(r bool){return true}", report.Error},
		{"invalid", "package demo\n//proof:ensures missing\nfunc F()(r int){return 1}", report.Invalid},
		{"unsupported", "package demo\n//proof:ensures true\nfunc F()(r int){panic(0)}", report.Unknown},
		{"timeout", "package demo\n//proof:ensures true\nfunc F()(r bool){return true}", report.Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := module(t, tc.src)
			if tc.name == "timeout" {
				cfg.Timeout = time.Nanosecond
			}
			if tc.name == "missingZ3" {
				t.Setenv("PATH", filepath.Join(runtime.GOROOT(), "bin"))
			}
			doc, err := goproof.Check(t.Context(), cfg)
			if err != nil || doc.Proven() || doc.Status != tc.want ||
				doc.Incomplete != (tc.name == "timeout" || tc.want == report.Error) {
				t.Fatalf("got %+v, %v", doc, err)
			}
			if tc.name == "missingZ3" && (doc.Counts.ByStatus[report.Error] != 1 || doc.Solver.Version != nil) {
				t.Fatalf("missing solver did not fail the selected goal: %+v", doc)
			}
		})
	}
}

func TestCheckInvocation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if d, err := goproof.Check(ctx, goproof.Config{}); !errors.Is(err, context.Canceled) || d.Proven() {
		t.Fatalf("canceled: %+v, %v", d, err)
	}
	if d, err := goproof.Check(t.Context(), goproof.Config{Timeout: -1}); err == nil || d.Proven() {
		t.Fatalf("negative timeout: %+v, %v", d, err)
	}
}
