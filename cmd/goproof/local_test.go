package main

import (
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/report"
)

func TestLocalSliceCLI(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const src = `package p
//line virtual.go:300
//proof:requires n==5
//proof:safe
//proof:ensures r==0
func Check(n int)(r int){
 a:=make([]int,n)
 for j:=range a {a[j]=j}
 return a[0]
}
`
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			env := []string{"GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=0"}
			check := func(s string, code int, status report.Status, opts ...string) string {
				t.Helper()
				writeSource(t, dir, "p.go", strings.ReplaceAll(s, "\n", "\r\n"))
				raw, stderr, actual := runCLI(t, bin, dir, env, append(opts, "-json", ".")...)
				d := decodeReport(t, raw)
				if actual != code || stderr != "" || d.Status != status || d.Schema != 1 || d.Proven() != (code == 0) || strings.Contains(raw, "virtual.go") {
					t.Fatal(actual, stderr, raw)
				}
				return raw
			}
			base := check(src, 0, report.Proven)
			writeSource(t, dir, "base.json", base)
			count := strings.Replace(src, "range a", "0;j<len(a);j++", 1)
			head := check(count, 0, report.Proven)
			writeSource(t, dir, "head.json", head)
			checkCLIComparison(t, bin, dir, base, head, 0)
			changed := check(strings.Replace(src, "r==0", "r>=0", 1), 0, report.Proven)
			writeSource(t, dir, "head.json", changed)
			checkCLIComparison(t, bin, dir, base, changed, 1, "ensures")
			for _, body := range []string{src, count} {
				bad := check(strings.Replace(body, "a[j]", "a[j+1]", 1), 1, report.Violated)
				// Only the signature may contain a result.
				if strings.Count(bad, "\"result\"") != 1 || strings.Contains(bad, "\"returnPos\"") {
					t.Fatal(bad)
				}
				d := decodeReport(t, bad)
				if d.Counts.ByStatus[report.Violated] != 2 {
					t.Fatal(bad)
				}
				for _, g := range d.Packages[0].Functions[0].Goals {
					w := g.Witnesses[0]
					f := w.Failure
					if f == nil || f.Phase != "body" || f.Kind != "indexOutOfRange" || f.Index != "5" || f.Length != "5" || f.Iteration != "4" || f.Pos.Line != 8 || w.Result != nil || len(w.Branches) != 0 {
						t.Fatal(f, w)
					}
				}
			}
			negative := check(strings.Replace(src, "n==5", "n==-1", 1), 1, report.Violated)
			f := decodeReport(t, negative).Packages[0].Functions[0].Goals[0].Witnesses[0].Failure
			if f == nil || f.Kind != "negativeLength" || f.Phase != "body" || f.Length != "-1" || f.Pos != (report.Position{File: "p.go", Line: 7, Byte: 5}) || strings.Contains(negative, "\"returnPos\"") || strings.Count(negative, "\"result\"") != 1 {
				t.Fatal(negative)
			}
			large := check(strings.Replace(src, "n==5", "n==600000000", 1), 2, report.Unknown)
			g := decodeReport(t, large).Packages[0].Functions[0].Goals[0]
			if len(g.Witnesses) != 0 || g.Diagnostics[0].Pos == nil || *g.Diagnostics[0].Pos != f.Pos || !strings.Contains(g.Diagnostics[0].Message, "allocation limit") {
				t.Fatal(large)
			}
			check(strings.Replace(src, "n==5", "n==5 && n==3", 1), 3, report.Invalid)
			check(src, 2, report.Unknown, "-timeout=0")
			check(strings.Replace(src, "for j:=", "b:=a; b[0]=0; for j:=", 1), 2, report.Unknown)
			check(src, 0, report.Proven)
		})
	}
}
