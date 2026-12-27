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
		writeSource(t, dir, pair[0]+"/value.go", "package p\nconst true="+pair[1]+"\nconst value="+pair[1]+"\n")
		writeSource(t, dir, pair[0]+"/check.go", `package p
//proof:ensures r == true
func Contract()(r bool){return !false}
//proof:ensures r
func Body()(r bool){return value}
`)
	}
	out, stderr, code := runCLI(t, bin, dir, nil, "-json", "./a", "./b")
	d := decodeReport(t, out)
	if code != 1 || stderr != "" || len(d.Packages) != 2 || d.Counts.ByStatus[report.Proven] != 2 || d.Counts.ByStatus[report.Violated] != 2 {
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
