package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/report"
)

func TestReadCLI(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const src = `package p
//proof:requires i>=0 && i<len(s)
//proof:safe
//proof:ensures r==s[i]
//proof:ensures true
func At(s []int,i int,p *int)(r int){return s[i]}
//proof:safe
//proof:ensures safe
func Always()(safe bool){return true}
func Plain(){}
`
	for _, arch := range []string{"386", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			env := []string{"GOOS=linux", "GOARCH=" + arch, "CGO_ENABLED=0"}
			check := func(s string, code int, status report.Status, opts ...string) string {
				t.Helper()
				writeSource(t, dir, "p.go", strings.ReplaceAll(s, "\n", "\r\n"))
				out, stderr, actual := runCLI(t, bin, dir, env, append(opts, "-json", ".")...)
				d := decodeReport(t, out)
				if actual != code || stderr != "" || d.Status != status || d.Schema != 1 || d.Proven() != (code == 0) {
					t.Fatalf("want %d %s, got %d %s%s", code, status, actual, out, stderr)
				}
				return out
			}
			compare := func(a, b string, code int, reason ...string) {
				t.Helper()
				writeSource(t, dir, "base.json", a)
				writeSource(t, dir, "head.json", b)
				checkCLIComparison(t, bin, dir, a, b, code, reason...)
			}
			base := check(src, 0, report.Proven)
			d := decodeReport(t, base)
			f := d.Packages[0].Functions[0]
			if d.Counts.Goals != 5 || d.Counts.Skipped != 1 || d.Counts.ByStatus[report.Proven] != 5 || f.Goals[0].Kind != "safe" || f.Goals[0].Expr != "" || f.Goals[0].Pos.Line != 3 || f.Goals[2].Kind != "" || f.Signature.Inputs[0].Type != "[]int" || f.Signature.Inputs[2].Type != "*int" {
				t.Fatal(d)
			}
			compare(base, base, 0)
			for _, tc := range []struct{ old, new, reason string }{
				{"//proof:safe\n", "", "safe -"},
				{"i>=0", "i>0", "requires"},
				{"p *int", "p *string", "signature"},
				{"ensures safe", "ensures true", "ensures"},
				{"//proof:safe", "//proof:ensures true", "safe -"},
			} {
				compare(base, check(strings.Replace(src, tc.old, tc.new, 1), 0, report.Proven), 1, tc.reason)
			}
			for _, tc := range []struct{ old, new string }{
				{"\"kind\":\"safe\"", "\"kind\":\"ensures\""},
				{"\"kind\":\"safe\"", "\"kind\":\"\""},
				{"\"kind\":\"safe\"", "\"kind\":null"},
				{"\"kind\":\"safe\"", "\"kind\":\"safe\",\"kind\":\"safe\""},
				{"\"expr\":\"\"", "\"expr\":\"true\""},
				{"\"expr\":\"true\"", "\"expr\":\"\",\"kind\":\"safe\""},
				{"\"expr\":\"true\"", "\"expr\":\"p==p\""},
				{"\"expr\":\"true\"", "\"expr\":\"len(p)>0\""},
				{"\"expr\":\"true\"", "\"expr\":\"*s==0\""},
				{"\"type\":\"[]int\"", "\"type\":\"[][]int\""},
				{"\"goals\":5", "\"goals\":4"},
			} {
				bad := strings.Replace(base, tc.old, tc.new, 1)
				if bad == base {
					t.Fatal(tc)
				}
				compare(bad, bad, 3, "BASE:")
			}
			for _, extra := range []string{
				"type V struct{N int}\n//proof:safe\nfunc G(s []V)(r int){return len(s)}",
				"const K=1\n//proof:ensures K==1\nfunc G(p *int)(r int){return}",
			} {
				raw := check(src+extra, 0, report.Proven)
				compare(raw, raw, 3, "BASE:")
			}
			const before = "package p\n//line other.go:800\n//proof:requires я != nil && len(я)==0\n//proof:safe\n//proof:ensures true\nfunc F(я []int)(r int){return я[0]}"
			bad := check(before, 1, report.Violated)
			d = decodeReport(t, bad)
			if strings.Contains(bad, "\"result\":null") || strings.Contains(bad, "\"returnPos\"") || d.Counts.ByStatus[report.Violated] != 2 {
				t.Fatal(bad)
			}
			for _, g := range d.Packages[0].Functions[0].Goals {
				w := g.Witnesses[0]
				failure := w.Failure
				pos := report.Position{File: "p.go", Line: 6, Byte: len("func F(я []int)(r int){return я") + 1}
				if w.ReturnPos != (report.Position{}) || w.Result != nil || failure == nil || failure.Phase != "body" || failure.Kind != "indexOutOfRange" || failure.Index != "0" || failure.Length != "0" || failure.Pos != pos || !reflect.DeepEqual(w.Inputs[0].Value, map[string]any{"length": "0", "elements": []any{}}) {
					t.Fatal(w, failure)
				}
			}
			compare(bad, bad, 3, "BASE:")
			const post = "package p\n//line other.go:800\n//proof:requires я == nil\n//proof:safe\n//proof:ensures ok == (*я>0)\nfunc F(я *int)(n int,ok bool){return 1,false}"
			d = decodeReport(t, check(post, 1, report.Violated))
			goals := d.Packages[0].Functions[0].Goals
			w := goals[1].Witnesses[0]
			if goals[0].Status != report.Proven || goals[1].Status != report.Violated || w.ReturnPos.Line != 6 || w.Failure == nil || w.Failure.Kind != "nilDereference" || w.Failure.Phase != "ensures" || w.Failure.Pos.Byte != len("//proof:ensures ok == (")+1 || w.Failure.Pos.Line != 5 || !reflect.DeepEqual(w.Result, []any{"1", false}) || !reflect.DeepEqual(w.Inputs[0].Value, map[string]any{"nil": true}) {
				t.Fatal(d)
			}
			text, stderr, code := runCLI(t, bin, dir, env, ".")
			if stderr != "" || code != 1 || !strings.Contains(text, "nil pointer dereference") || !strings.Contains(text, "n=1 ok=false") || !strings.Contains(text, "Proven p.F safe") || strings.Contains(text, "other.go") {
				t.Fatal(text, stderr, code)
			}
			check("package p\nfunc F(s []int)(r int){return s[0]}", 2, report.NoTargets)
			for _, line := range []string{"safe 1", "safe\n//proof:safe", "requires len(s)>0", "ensures s==s"} {
				check("package p\n//proof:"+line+"\nfunc F(s []int)(r int){return s[0]}", 3, report.Invalid)
			}
			check("package p\n//proof:safe\nfunc F(s []int)(r int){return s[-1]}", 3, report.Error)
			check("package p\n//proof:safe\nfunc F(s []int)(r int){if false{s[0]=1};return}", 2, report.Unknown)
			timed := decodeReport(t, check(src, 2, report.Unknown, "-timeout=0"))
			if !timed.Incomplete || timed.Counts.Open != 5 {
				t.Fatal(timed)
			}
		})
	}
}

func TestReadRecordsCLI(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const prefix = `package p
type Row struct{Code,Layout string;N,Rate int}
//line other.go:500
`
	const first = "len(ряды)==1 && ряды[0].Code==p.Code"
	const rest = " && ряды[0].N==p.N && ряды[0].Layout==p.Layout && ряды[0].Rate==p.Rate"
	const match = first + rest
	const reversed = "ряды[0].Code==p.Code && len(ряды)==1" + rest
	const goal = "//proof:ensures ok == ("
	const signature = "func Match(ряды []Row,p Row)(ok bool){return "
	for _, arch := range []string{"386", "amd64"} {
		for _, tc := range []struct {
			name, condition, body, phase string
			code                         int
			returned                     bool
		}{
			{"complete", match, match, "", 0, false},
			{"body", match, reversed, "body", 1, false},
			{"ensures", reversed, match, "ensures", 1, false},
			{"lost", match, strings.TrimSuffix(match, " && ряды[0].Rate==p.Rate"), "", 1, true},
			{"reject", match, "false", "", 1, false},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				source := prefix + goal + tc.condition + ")\n" + signature + tc.body + "}"
				writeSource(t, dir, "rows.go", strings.ReplaceAll(source, "\n", "\r\n"))
				out, stderr, code := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=" + arch}, "-json", ".")
				d := decodeReport(t, out)
				if code != tc.code || stderr != "" || d.Counts.Goals != 1 || d.Proven() != (code == 0) {
					t.Fatal(code, out, stderr)
				}
				if code == 0 {
					return
				}
				g := d.Packages[0].Functions[0].Goals[0]
				if g.Status != report.Violated || len(g.Witnesses) != 1 || g.Pos.Line != 4 || g.Pos.Byte != 1 {
					t.Fatal(g)
				}
				w := g.Witnesses[0]
				if tc.phase != "body" && (w.ReturnPos.Line != 5 || w.Result != tc.returned) {
					t.Fatal(w)
				}
				if tc.phase != "" {
					col, line := len(signature+"ряды")+1, 5
					if tc.phase == "ensures" {
						col, line = len(goal+"ряды")+1, 4
					}
					if w.Failure == nil || w.Failure.Pos != (report.Position{File: "rows.go", Line: line, Byte: col}) || w.Failure.Phase != tc.phase || w.Failure.Index != "0" || w.Failure.Length != "0" {
						t.Fatal(out)
					}
					return
				}
				cells := w.Inputs[0].Value.(map[string]any)
				entries := cells["elements"].([]any)
				if w.Failure != nil || cells["length"] != "1" || len(entries) != 1 || entries[0].(map[string]any)["name"] != "0" {
					t.Fatal(w)
				}
				fields := entries[0].(map[string]any)["value"].([]any)
				other := w.Inputs[1].Value.([]any)
				if len(fields) != 4 || !reflect.DeepEqual(fields[:3], other[:3]) || reflect.DeepEqual(fields[3], other[3]) != (!tc.returned) {
					t.Fatal(w)
				}
			})
		}
	}
}
