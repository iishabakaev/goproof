package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/report"
)

func TestRecordCLI(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	bin, dir := buildCLI(t), tempModule(t)
	if err := os.Mkdir(filepath.Join(dir, "schema"), 0755); err != nil {
		t.Fatal(err)
	}
	writeSource(t, dir, "schema/types.go", `package catalog
type Kind string
type Count int
type End struct{ Tag string }
type Ticket struct{ Kind Kind; N Count; From,To End }
type Batch struct{ Name string; N Count }
const Local Kind="desk"
const Remote Kind="web"
`)
	const body = `package route
import d "example.org/test/schema"
//proof:ensures r == ((q.Kind == d.Local || q.Kind == d.Remote) && q.N > 0 && q.N == b.N && q.From.Tag == b.Name)
func Match(q d.Ticket, b d.Batch)(r bool){
 if q.Kind!=d.Local && q.Kind!=d.Remote { return false }
 return q.N > 0 && q.N == b.N && q.From.Tag == b.Name
}
`
	const fixed = `//proof:requires q.From.Tag == "a  b" && q.To.Tag == "" && b.Name == q.From.Tag && q.N == b.N && `
	for _, arch := range []string{"386", "amd64"} {
		env := []string{"GOOS=linux", "GOARCH=" + arch}
		for _, tc := range []struct {
			name, change, guard string
			code                int
			result              bool
		}{
			{"all", "", "", 0, false},
			{"swap", "q.N > 0 && q.N == b.N && q.To.Tag == b.Name", `q.N == 5 && q.Kind == "desk"`, 1, false},
			{"negative", "q.N == b.N && q.From.Tag == b.Name", `q.N == -1 && q.Kind == "web"`, 1, true},
			{"zero", "q.N == b.N && q.From.Tag == b.Name", `q.N == 0 && q.Kind == "desk"`, 1, true},
			{"reject", "false", `q.N == 2 && q.Kind == "web"`, 1, false},
			{"impossible", "", `q.Kind == "web" && q.Kind != d.Remote`, 3, false},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				src := body
				if tc.change != "" {
					src = strings.Replace(src, "return q.N > 0 && q.N == b.N && q.From.Tag == b.Name", "return "+tc.change, 1)
				}
				if tc.guard != "" {
					src = strings.Replace(src, "//proof:ensures", fixed+tc.guard+"\n//proof:ensures", 1)
				}
				writeSource(t, dir, "route.go", strings.ReplaceAll(src, "\n", "\r\n"))
				out, stderr, code := runCLI(t, bin, dir, env, "-json", ".")
				doc := decodeReport(t, out)
				if stderr != "" || code != tc.code || doc.Incomplete || len(doc.Packages) != 1 || doc.Counts.Goals != 1 ||
					doc.Packages[0].Path != "example.org/test" || doc.Status != map[int]report.Status{0: report.Proven, 1: report.Violated, 3: report.Invalid}[tc.code] {
					t.Fatalf("exit %d: %s%s", code, out, stderr)
				}
				if tc.code != 1 {
					return
				}
				goal := doc.Packages[0].Functions[0].Goals[0]
				if goal.Status != report.Violated || len(goal.Witnesses) != 1 || goal.Pos != (report.Position{File: "route.go", Line: 4, Byte: 1}) {
					t.Fatal(goal)
				}
				w := goal.Witnesses[0]
				if len(w.Inputs) != 2 || w.Inputs[0].Name != "q" || w.Inputs[1].Name != "b" || w.Result != tc.result ||
					w.ReturnPos != (report.Position{File: "route.go", Line: 7, Byte: 2}) || len(w.Branches) != 1 || w.Branches[0].Taken ||
					w.Branches[0].Pos != (report.Position{File: "route.go", Line: 6, Byte: 5}) || w.Branches[0].Expr != "q.Kind!=d.Local && q.Kind!=d.Remote" {
					t.Fatal(w)
				}
				n := map[string]string{"swap": "5", "negative": "-1", "zero": "0", "reject": "2"}[tc.name]
				kind := `"desk"`
				if tc.name == "negative" || tc.name == "reject" {
					kind = `"web"`
				}
				want := []report.Input{
					{Name: "q", Value: []report.Input{
						{Name: "Kind", Value: kind}, {Name: "N", Value: n},
						{Name: "From", Value: []report.Input{{Name: "Tag", Value: `"a  b"`}}},
						{Name: "To", Value: []report.Input{{Name: "Tag", Value: `""`}}},
					}},
					{Name: "b", Value: []report.Input{{Name: "Name", Value: `"a  b"`}, {Name: "N", Value: n}}},
				}
				got, _ := json.Marshal(w.Inputs)
				expected, _ := json.Marshal(want)
				if !bytes.Equal(got, expected) {
					t.Fatalf("inputs %s want %s", got, expected)
				}
				if tc.name == "swap" {
					text, stderr, code := runCLI(t, bin, dir, env, ".")
					if code != 1 || stderr != "" {
						t.Fatal(code, text, stderr)
					}
					for _, part := range []string{`q={Kind: "desk", N: 5, From: {Tag: "a  b"}, To: {Tag: ""}} b={Name: "a  b", N: 5}`, "r=false", "route.go:7:2: Violated", "route.go:4:1:", "d.Remote: false"} {
						if !strings.Contains(text, part) {
							t.Fatalf("missing %q: %s", part, text)
						}
					}
				}
			})
		}
		writeSource(t, dir, "route.go", body)
		text, stderr, code := runCLI(t, bin, dir, env, "-timeout=0", ".")
		if code != 2 || stderr != "" || !strings.Contains(text, "Unknown(timeout)") {
			t.Fatal(code, text, stderr)
		}
		writeSource(t, dir, "route.go", strings.Replace(body, "return q.N > 0", "return q.From.Tag < q.To.Tag && q.N > 0", 1))
		text, stderr, code = runCLI(t, bin, dir, env, ".")
		if code != 2 || stderr != "" || !strings.Contains(text, "route.go:6:20: Unknown") {
			t.Fatal(code, text, stderr)
		}
	}
}

func TestConstantIsolationAndComparison(t *testing.T) {
	if _, err := exec.LookPath("z3"); errors.Is(err, exec.ErrNotFound) {
		t.Skip("requires real Z3")
	} else if err != nil {
		t.Fatal(err)
	}
	bin, dir := buildCLI(t), tempModule(t)
	for _, pair := range [][2]string{{"a", "!false"}, {"b", "false"}} {
		if err := os.Mkdir(filepath.Join(dir, pair[0]), 0755); err != nil {
			t.Fatal(err)
		}
		fields := "A,B"
		if pair[0] == "b" {
			fields = "B,A"
		}
		writeSource(t, dir, pair[0]+"/value.go", "package p\nconst true="+pair[1]+"\nconst value="+pair[1]+"\ntype T struct{"+fields+" int}\n")
		writeSource(t, dir, pair[0]+"/check.go", `package p
//proof:ensures r == true
func Contract()(r bool){return !false}
//proof:ensures r
func Body()(r bool){return value}
//proof:ensures r == 1
func LocalType()(r int){x:=T{1,2};return x.A}
//proof:ensures r
func LocalConstant()(r bool){x:=value;return x}
`)
	}
	out, stderr, code := runCLI(t, bin, dir, nil, "-json", "./a", "./b")
	d := decodeReport(t, out)
	if code != 1 || stderr != "" || len(d.Packages) != 2 || d.Counts.ByStatus[report.Proven] != 4 || d.Counts.ByStatus[report.Violated] != 4 {
		t.Fatal(code, out, stderr)
	}
	for i, p := range d.Packages {
		for _, f := range p.Functions {
			if f.Status != []report.Status{report.Proven, report.Violated}[i] || f.ExternalConstants != (f.Name == "Contract") {
				t.Fatal(p)
			}
		}
	}

	compare := func(base, head string, want int, reasons ...string) {
		t.Helper()
		writeSource(t, dir, "base.json", base)
		writeSource(t, dir, "head.json", head)
		checkCLIComparison(t, bin, dir, base, head, want, reasons...)
	}
	single := func(src string) string {
		t.Helper()
		writeSource(t, dir, "p.go", src)
		out, stderr, code := runCLI(t, bin, dir, nil, "-json", ".")
		if code != 0 || stderr != "" {
			t.Fatal(code, out, stderr)
		}
		return out
	}
	const source = `package p
//proof:ensures r == x && "a  b" != ""
func F(x string)(r string){return x}
`
	plain := single(source)
	compare(plain, single(strings.Replace(source, "r == x", "r==x", 1)), 0)
	compare(plain, single(strings.Replace(source, "a  b", "a b", 1)), 1, "ensures")
	named := single("package p\ntype T struct{S string}\n//proof:ensures r==t.S\nfunc F(t T)(r string){return t.S}")
	compare(named, named, 3, "signature")
	shadow := single("package p\nconst true=false\n//proof:ensures r==true\nfunc F()(r bool){return false}")
	compare(shadow, shadow, 3, "external constants")
	compare(plain, shadow, 3, "HEAD:")
}

func TestTupleCLI(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const src = `package route
//line fake.go:400
//proof:requires x != y
//proof:ensures a == x && b == y && s == "ok" && !flag
func F(x,y int)(a,b int,s string,flag bool){
 if x!=y {a,b=x,y; s="ok"}
 return
}
`
	check := func(code int, source string, args ...string) string {
		t.Helper()
		writeSource(t, dir, "route.go", source)
		out, stderr, got := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=386"}, args...)
		if got != code || stderr != "" {
			t.Fatal(got, out, stderr)
		}
		return out
	}
	base := check(0, src, "-json", ".")
	compare := func(other string, want int, reasons ...string) {
		t.Helper()
		writeSource(t, dir, "base.json", base)
		writeSource(t, dir, "head.json", other)
		checkCLIComparison(t, bin, dir, base, other, want, reasons...)
	}
	compare(base, 0)
	compare(check(0, strings.Replace(src, "(a,b int", "(b,a int", 1), "-json", "."), 1, "signature", "(b int, a int, s string, flag bool)")
	compare(check(0, src, "-timeout=7s", "-json", "."), 2, "budget")
	// Both declarations still satisfy the same conditions if a spare
	// result changes type. Only the signature should differ.
	spare := strings.Replace(src, "flag bool", "flag bool,extra int", 1)
	base = check(0, spare, "-json", ".")
	compare(check(0, strings.Replace(spare, "extra int", "extra bool", 1), "-json", "."), 1, "signature", "extra bool")
	compare(strings.Replace(base, `"results":`, `"result":{"name":"x","type":"int"},"results":`, 1), 3, "result")
	compare(strings.Replace(base, `"name":"extra"`, `"name":"a"`, 1), 3, "signature")
	compare(strings.Replace(base, `"name":"extra"`, `"name":"extra","alias":1`, 1), 3, "unexpected key")
	compare(strings.Replace(base, `"name":"extra","type":"int"`, `"name":"extra","type":"uint"`, 1), 3, "signature")
	bad := strings.Replace(src, "a,b=x,y", "a,b=y,x", 1)
	d := decodeReport(t, check(1, bad, "-json", "."))
	f := d.Packages[0].Functions[0]
	if len(f.Signature.Results) != 4 || f.Signature.Result != (report.Parameter{}) || len(f.Goals[0].Witnesses) != 1 {
		t.Fatal(f)
	}
	w := f.Goals[0].Witnesses[0]
	result := w.Result.([]any)
	if len(result) != 4 || w.Inputs[0].Value == w.Inputs[1].Value || result[0] != w.Inputs[1].Value || result[1] != w.Inputs[0].Value || result[2] != `"ok"` || result[3] != false ||
		len(w.Branches) != 1 || !w.Branches[0].Taken || w.Branches[0].Pos != (report.Position{File: "route.go", Line: 6, Byte: 5}) ||
		f.Goals[0].Pos != (report.Position{File: "route.go", Line: 4, Byte: 1}) || w.ReturnPos != (report.Position{File: "route.go", Line: 7, Byte: 2}) {
		t.Fatal(w)
	}
	text := check(1, bad, ".")
	for _, part := range []string{"route.go:7:2: Violated", "route.go:4:1:", "x!=y: true", "a=", " b=", ` s="ok" flag=false`} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q: %s", part, text)
		}
	}
	named := `package p
type Box struct{N int}
//proof:ensures ok && r.N == n
func Pack(n int)(r Box,ok bool){return Box{n},true}
`
	base = check(0, named, "-json", ".")
	compare(base, 3, "cannot reconstruct signature")
	failed := decodeReport(t, check(3, strings.Replace(named, "Box{n},true", "true,Box{n}", 1), "-json", "."))
	if failed.Status != report.Error || !failed.Incomplete {
		t.Fatal(failed)
	}
}
