package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/internal/report"
)

type compareRevision struct {
	files                    map[string]string
	arch, tags               string
	goals, skipped, violated int
}

func (r compareRevision) analyze(t *testing.T, bin, dir string) string {
	t.Helper()
	for name, src := range r.files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0755); err != nil {
			t.Fatal(err)
		}
		writeSource(t, dir, name, src)
	}
	arch := r.arch
	if arch == "" {
		arch = "386"
	}
	args := []string{"-json"}
	if r.tags != "" {
		args = append(args, "-tags="+r.tags)
	}
	out, stderr, code := runCLI(t, bin, dir, []string{"GOENV=off", "GOOS=linux", "GOARCH=" + arch}, append(args, "./...")...)
	var doc report.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("analysis exit %d: %v\n%s%s", code, err, out, stderr)
	}
	want, status, proven := 0, report.Proven, r.goals
	switch {
	case r.goals == 0:
		want, status = 2, report.NoTargets
	case r.violated > 0:
		want, status, proven = 1, report.Violated, r.goals-r.violated
	}
	c := doc.Counts
	if code != want || stderr != "" || doc.Status != status || doc.Incomplete ||
		c.Goals != r.goals || c.Skipped != r.skipped ||
		c.ByStatus[report.Proven] != proven || c.ByStatus[report.Violated] != r.goals-proven {
		t.Fatalf("want exit %d, %s, %d goals (%d proven), %d skipped; got exit %d\n%s%s", want, status, r.goals, proven, r.skipped, code, out, stderr)
	}
	return out
}

func checkCLIComparison(t *testing.T, bin, dir, base, head string, want int, reasons ...string) {
	t.Helper()
	a, b := filepath.Join(dir, "base.json"), filepath.Join(dir, "head.json")
	out, stderr, code := runCLI(t, bin, dir, []string{"PATH="}, "-compare", a, b)
	for file, before := range map[string]string{a: base, b: head} {
		data, err := os.ReadFile(file)
		if before == "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if before == "" || err != nil || string(data) != before {
			t.Errorf("comparison changed %s (read error %v)", file, err)
		}
	}
	if code != want || (want == 3 && out != "") || (want != 3 && stderr != "") ||
		(want == 0 && out != "scope unchanged\n") {
		t.Fatalf("want comparison exit %d, got %d: stdout %q stderr %q", want, code, out, stderr)
	}
	if strings.Contains(out, " -> Skipped ") && strings.Contains(out, "example.org/test/sub.") {
		t.Errorf("unexpected change in untouched package: %s", out)
	}
	for _, reason := range reasons {
		if !strings.Contains(out+stderr, reason) {
			t.Errorf("missing %q in %q", reason, out+stderr)
		}
	}
}

func TestCLICompare(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	}
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	bin := buildCLI(t)
	src := string(data)
	single := func(s string, n int) compareRevision {
		return compareRevision{files: map[string]string{"allocate.go": s}, goals: n}
	}
	edit := func(old, new string) string { return strings.Replace(src, old, new, 1) }
	const (
		pkg    = "example.org/test"
		fn     = pkg + ".Allocate "
		sub    = pkg + "/sub.Allocate "
		upper  = "//proof:ensures " + allocateUpper + "\n"
		lower  = "//proof:ensures " + allocateLower + "\n"
		accept = "//proof:ensures " + allocateAccept + "\n"
		lost   = fn + "ensures - allocate.go:10:1 " + allocateAccept + " (1 -> 0)"
	)
	original := single(src, 4)
	bare := src[:strings.Index(src, "//proof:")] + src[strings.Index(src, "func Allocate"):]
	pair := compareRevision{files: map[string]string{"allocate.go": src, "sub/allocate.go": src}, goals: 8}
	duplicate := single(edit(upper, upper+upper), 5)
	neighbor := compareRevision{files: map[string]string{"allocate.go": src, "other.go": edit("func Allocate", "func Other")}, goals: 8}
	withoutContract := compareRevision{files: map[string]string{"allocate.go": bare, "other.go": neighbor.files["other.go"]}, goals: 4, skipped: 1}
	excluded := compareRevision{files: map[string]string{"allocate.go": "//go:build extra\n\n" + src, "other.go": neighbor.files["other.go"]}, goals: 4}
	byTag := excluded
	byTag.tags = "extra"
	byTag.goals = 8
	lastTagged := single("//go:build extra\n\n"+src, 4)
	lastTagged.files["empty.go"] = "package allocate\n"
	lastTagged.tags = "extra"
	noTargets := compareRevision{files: lastTagged.files}
	tagged := single(src, 4)
	tagged.tags = "extra"
	wide := single(src, 4)
	wide.arch = "amd64"
	badReturn := single(edit(allocateAlwaysSum.before, allocateAlwaysSum.after), 4)
	badReturn.violated = 3
	for _, tc := range []struct {
		name       string
		base, head compareRevision
		code       int
		reasons    []string
	}{
		{"NewRoot", original, original, 0, nil},
		{"Comment", original, single("// shifted\n"+src, 4), 0, nil},
		{"Whitespace", original, single(edit(allocateUpper, "result<=limit"), 4), 0, nil},
		{"Reorder", original, single(edit(upper+lower, lower+upper), 4), 0, nil},
		{"Body", original, single(edit("return used + amount", "return amount + used"), 4), 0, nil},
		{"RemoveGoal", original, single(edit(accept, ""), 3), 1, []string{lost}},
		{"ReplaceWithDuplicate", original, single(edit(accept, upper), 4), 1,
			[]string{lost, fn + "ensures + allocate.go:8:1, allocate.go:10:1 " + allocateUpper + " (1 -> 2)"}},
		{"NarrowRequires", original, single(edit("amount >= 0", "amount == 0"), 4), 1,
			[]string{fn + "requires - allocate.go:7:1 amount >= 0 (1 -> 0)", fn + "requires + allocate.go:7:1 amount == 0 (0 -> 1)"}},
		{"AddGoal", original, single(edit(accept, accept+"//proof:ensures true\n"), 5), 1,
			[]string{fn + "ensures + allocate.go:11:1 true (0 -> 1)"}},
		{"Signature", original, single(edit("amount int", "amount int, flag bool"), 4), 1,
			[]string{fn + "signature allocate.go:12:1", "amount int) (result int) -> allocate.go:12:1", "amount int, flag bool) (result int)"}},
		{"RenameFile", original,
			compareRevision{files: map[string]string{"other.go": src}, goals: 4}, 1,
			[]string{pkg + " file removed allocate.go", pkg + " file added other.go", fn + "moved allocate.go:12:1 -> other.go:12:1"}},
		{"SameName", pair, pair, 0, nil},
		{"RemoveRootContract", pair,
			compareRevision{files: map[string]string{"allocate.go": bare, "sub/allocate.go": src}, goals: 4, skipped: 1}, 1,
			[]string{fn + "Proven allocate.go:12:1 -> Skipped allocate.go:5:1", lost}},
		{"RemovePackage", pair, original, 1,
			[]string{pkg + "/sub package removed", pkg + "/sub file removed allocate.go", sub + "function removed allocate.go:12:1"}},
		{"LastContract", original,
			compareRevision{files: map[string]string{"allocate.go": bare}, skipped: 1}, 3,
			[]string{"HEAD: status NoTargets"}},
		{"BadReturn", original, badReturn, 3, []string{"HEAD: status Violated"}},
		{"Tags", original, tagged, 2, []string{`build.tags: []string(nil) -> []string{"extra"}`}},
		{"Architecture", original, wide, 2, []string{`build.goarch: "386" -> "amd64"`, "build.intBits: 32 -> 64"}},
		{"ReorderDuplicates", duplicate, single(edit(upper+lower, lower+upper+upper), 5), 0, nil},
		{"RemoveDuplicate", duplicate, original, 1,
			[]string{fn + "ensures - allocate.go:8:1, allocate.go:9:1 " + allocateUpper + " (2 -> 1)"}},
		{"MovePackage", original,
			compareRevision{files: map[string]string{"sub/allocate.go": src}, goals: 4}, 1,
			[]string{fn + "function removed allocate.go:12:1", sub + "function added allocate.go:12:1"}},
		{"ExcludeFile", neighbor, excluded, 1, []string{pkg + " file removed allocate.go", fn + "function removed allocate.go:12:1"}},
		{"TagsExcludeFile", byTag, excluded, 2, []string{`build.tags: []string{"extra"} -> []string(nil)`}},
		{"TagsNoTargets", lastTagged, noTargets, 3, []string{"HEAD: status NoTargets"}},
		{"RemoveBesideProven", neighbor, withoutContract, 1, []string{fn + "Proven allocate.go:12:1 -> Skipped allocate.go:5:1", lost}},
		{"AddSkipped", original, compareRevision{files: map[string]string{"allocate.go": src + "\nfunc Plain() {}\n"}, goals: 4, skipped: 1}, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			baseDir := tempModule(t)
			base := tc.base.analyze(t, bin, baseDir)
			writeSource(t, dir, "base.json", base)
			headDir := filepath.Join(dir, "next copy")
			run := func(r compareRevision) string {
				t.Helper()
				if err := os.Mkdir(headDir, 0755); err != nil {
					t.Fatal(err)
				}
				mod, err := os.ReadFile(filepath.Join(baseDir, "go.mod"))
				if err != nil {
					t.Fatal(err)
				}
				writeSource(t, headDir, "go.mod", string(mod))
				head := r.analyze(t, bin, headDir)
				writeSource(t, dir, "head.json", head)
				return head
			}
			head := run(tc.head)
			checkCLIComparison(t, bin, dir, base, head, tc.code, tc.reasons...)
			if err := os.RemoveAll(headDir); err != nil {
				t.Fatal(err)
			}
			checkCLIComparison(t, bin, dir, base, run(tc.base), 0)
		})
	}
	for _, tc := range []struct{ name, reason string }{
		{"TruncatedBase", "BASE: unexpected end of JSON input"},
		{"MissingBase", "BASE: open "},
		{"UnknownSchema", "BASE: unsupported schema 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			base := original.analyze(t, bin, tempModule(t))
			head := original.analyze(t, bin, tempModule(t))
			writeSource(t, dir, "base.json", base)
			writeSource(t, dir, "head.json", head)
			checkCLIComparison(t, bin, dir, base, head, 0)
			damaged := base
			switch tc.name {
			case "TruncatedBase":
				damaged = base[:len(base)/2]
			case "MissingBase":
				damaged = ""
			case "UnknownSchema":
				damaged = strings.Replace(base, `"schema":1`, `"schema":2`, 1)
			}
			if damaged == "" {
				if err := os.Remove(filepath.Join(dir, "base.json")); err != nil {
					t.Fatal(err)
				}
			} else {
				writeSource(t, dir, "base.json", damaged)
			}
			checkCLIComparison(t, bin, dir, damaged, head, 3, tc.reason)
			writeSource(t, dir, "base.json", base)
			checkCLIComparison(t, bin, dir, base, head, 0)
		})
	}
}
