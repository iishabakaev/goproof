package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/report"
)

func TestCallCLI(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const caller = `package p
//line virtual.go:100
//proof:requires я > 0
//proof:ensures r == я && ok
func F(я int)(r int,ok bool){
 if я>0 {return (pair)(я)}
 return 0,false
}
func Plain(){}
`
	const helper = `package p
//line imagined.go:900
//proof:requires n > 0
//proof:ensures true
func pair(n int)(a int,b bool){
 if n>0{return n,true}
 return 0,false
}
`
	writeSource(t, dir, "a.go", caller)
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			env := []string{"GOOS=linux", "GOARCH=" + arch, "GOMAXPROCS=1"}
			check := func(want int, src string, opts ...string) string {
				t.Helper()
				writeSource(t, dir, "z.go", src)
				out, stderr, code := runCLI(t, bin, dir, env, append(opts, ".")...)
				if code != want || stderr != "" {
					t.Fatalf("exit %d, want %d, %s%s", code, want, out, stderr)
				}
				return out
			}
			compare := func(base, head string, want int, reasons ...string) {
				t.Helper()
				writeSource(t, dir, "base.json", base)
				writeSource(t, dir, "head.json", head)
				checkCLIComparison(t, bin, dir, base, head, want, reasons...)
			}
			base := check(0, helper, "-json")
			d := decodeReport(t, base)
			fs := d.Packages[0].Functions
			if !d.Proven() || d.Counts.Goals != 2 || d.Counts.Skipped != 1 || fs[0].Name != "F" || fs[1].Status != report.Skipped ||
				fs[2].Name != "pair" || len(fs[0].Signature.Results) != 2 || fs[0].ExternalConstants {
				t.Fatal(d)
			}
			compare(base, base, 0)
			compare(base, check(0, strings.Replace(helper, "return n,true", "return n+0,true", 1), "-json"), 0)
			compare(base, check(0, strings.Replace(helper, "n > 0", "n >= 0", 1), "-json"), 1, "requires", "pair")
			bad := strings.Replace(helper, "return n,true", "return 0,true", 1)
			violated := check(1, bad, "-json")
			compare(base, violated, 3, "HEAD:")
			f := decodeReport(t, violated).Packages[0].Functions[0]
			w := f.Goals[0].Witnesses[0]
			if f.Status != report.Violated || f.Goals[0].Pos != (report.Position{File: "a.go", Line: 4, Byte: 1}) ||
				w.ReturnPos != (report.Position{File: "a.go", Line: 6, Byte: 11}) || len(w.Branches) != 1 || w.Branches[0].Expr != "я>0" ||
				!w.Branches[0].Taken || !reflect.DeepEqual(w.Result, []any{"0", true}) {
				t.Fatal(f)
			}
			strict := strings.Replace(helper, "n > 0", "n > 1", 1)
			unknown := check(2, strict, "-json")
			compare(unknown, unknown, 3, "BASE:")
			f = decodeReport(t, unknown).Packages[0].Functions[0]
			at := report.Position{File: "a.go", Line: 6, Byte: 18}
			if f.Status != report.Unknown || len(f.Goals[0].Witnesses) != 0 || *f.Diagnostics[0].Pos != at || *f.Goals[0].Diagnostics[0].Pos != at {
				t.Fatal(f)
			}
			out := check(2, strict)
			for _, s := range []string{"a.go:6:18: call pair: requires n > 1", "z.go:3:1", "Unknown p.F ensures r == я && ok"} {
				if !strings.Contains(out, s) || strings.Contains(out, "virtual.go:") || strings.Contains(out, "imagined.go:") {
					t.Fatal(out)
				}
			}
			d = decodeReport(t, check(2, helper, "-timeout=0", "-json"))
			if d.Counts.Open != 2 || !d.Incomplete || d.Counts.ByStatus[report.Unknown] != 2 {
				t.Fatal(d)
			}
			for _, tc := range []struct {
				change string
				code   int
				status report.Status
			}{
				{"//proof:ensures true\n//proof:ensures a != n", 1, report.Violated},
				{"//proof:requires n <= 0\n//proof:ensures true", 3, report.Invalid},
				{"//proof:ensures missing", 3, report.Invalid},
			} {
				d = decodeReport(t, check(tc.code, strings.Replace(helper, "//proof:ensures true", tc.change, 1), "-json"))
				fs = d.Packages[0].Functions
				if fs[0].Status != report.Unknown || fs[2].Status != tc.status || d.Status != tc.status {
					t.Fatal(d)
				}
			}
			for _, tc := range []struct{ extra, reason string }{
				{"type Box struct{N int}\n//proof:ensures r == b.N\nfunc Read(b Box)(r int){return b.N}", "cannot reconstruct signature"},
				{"type Box struct{N int}\n//proof:ensures r.N == n\nfunc Boxed(n int)(r Box){return Box{n}}", "cannot reconstruct signature"},
				{"const x=1\n//proof:ensures r == x\nfunc Value()(r int){return 1}", "external constants"},
			} {
				raw := check(0, helper+tc.extra, "-json")
				compare(raw, raw, 3, tc.reason)
			}
		})
	}
}

func TestCallPackageIsolation(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	for _, name := range []string{"a", "b"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatal(err)
		}
		writeSource(t, dir, name+"/caller.go", `package p
//proof:ensures r
func F()(r bool){return mid()}
//proof:ensures true
func mid()(r bool){return leaf()}
`)
		value := "true"
		if name == "b" {
			value = "false"
		}
		writeSource(t, dir, name+"/helper.go", "package p\n//proof:ensures true\nfunc leaf()(r bool){return "+value+"}\n")
	}
	for _, arch := range []string{"386", "amd64"} {
		out, stderr, code := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=" + arch}, "-json", "./b", "./a")
		d := decodeReport(t, out)
		if code != 1 || stderr != "" || len(d.Packages) != 2 || d.Counts.ByStatus[report.Proven] != 5 || d.Counts.ByStatus[report.Violated] != 1 ||
			d.Packages[0].Functions[0].Status != report.Proven || d.Packages[1].Functions[0].Status != report.Violated {
			t.Fatal(code, out, stderr)
		}
	}
}
