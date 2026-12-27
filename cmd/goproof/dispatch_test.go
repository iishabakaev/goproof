package main

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/iishabakaev/goproof/report"
)

// The same six promises apply to every implementation. Only two
// additional runs pin the boundary cases of the missing positive check.
func TestDispatchMutations(t *testing.T) {
	selectionZ3(t)
	bin, dir := buildCLI(t), tempModule(t)
	const prefix = `package mail
type Order struct{N int; From,To string; Fast bool}
type Receipt struct{Copy Order; Redirect bool; Fee int}
`
	const goals = `//proof:ensures ok == (q.N > 0 && q.N == count && q.From == office)
//proof:ensures !ok || (a.Redirect == (q.From != q.To))
//proof:ensures !ok || !q.Fast || a.Fee == 5
//proof:ensures !ok || q.Fast || a.Fee == 0
//proof:ensures !ok || (a.Copy.N == q.N && a.Copy.From == q.From && a.Copy.To == q.To && a.Copy.Fast == q.Fast)
//proof:ensures ok || (!a.Redirect && a.Fee == 0 && a.Copy.N == 0 && a.Copy.From == "" && a.Copy.To == "" && !a.Copy.Fast)
`
	const body = `func Send(q Order, count int, office string)(a Receipt,ok bool){
 if q.N <= 0 || q.N != count || q.From != office {
  return Receipt{},false
 }
 fee:=0
 if q.Fast {fee=5}
 return Receipt{Fee:fee, Copy:q, Redirect:q.From!=q.To},true
}
`
	for _, arch := range []string{"386", "amd64"} {
		for _, tc := range []struct {
			name, from, to, fixed string
			line                  int
		}{
			{"valid", "", "", "", 0},
			{"no minimum", "q.N <= 0 || ", "", "", 4},
			{"negative", "q.N <= 0 || ", "", "-1", 4},
			{"zero", "q.N <= 0 || ", "", "0", 4},
			{"destination", "q.From != office", "q.To != office", "", 4},
			{"reject", "if q.N", "if true || q.N", "", 4},
			{"invert", "q.From!=q.To", "q.From==q.To", "", 5},
			{"priority", "fee=5", "fee=4", "", 6},
			{"ordinary", "fee:=0", "fee:=1", "", 7},
			{"copy", "Copy:q", "Copy:Order{From:q.From,To:q.To,Fast:q.Fast}", "", 8},
			{"refusal", "Receipt{}", "Receipt{Fee:1}", "", 9},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				head, offset := prefix, 0
				if tc.fixed != "" {
					head += fmt.Sprintf("//proof:requires q.N == %s && count == %s\n", tc.fixed, tc.fixed)
					offset = 1
				}
				writeSource(t, dir, "mail.go", head+goals+strings.Replace(body, tc.from, tc.to, 1))
				out, stderr, code := runCLI(t, bin, dir, []string{"GOOS=linux", "GOARCH=" + arch}, "-json", ".")
				d := decodeReport(t, out)
				if stderr != "" || d.Incomplete || d.Counts.Goals != 6 {
					t.Fatal(code, out, stderr)
				}
				if tc.line == 0 {
					if code != 0 || !d.Proven() {
						t.Fatal(code, out)
					}
					return
				}
				if code != 1 || d.Status != report.Violated || d.Counts.ByStatus[report.Proven] != 5 {
					t.Fatal(code, out)
				}
				g := d.Packages[0].Functions[0].Goals[tc.line-4]
				position := func(line, col int) report.Position {
					return report.Position{File: "mail.go", Line: line + offset, Byte: col}
				}
				if g.Status != report.Violated || len(g.Witnesses) == 0 || g.Pos != position(tc.line, 1) {
					t.Fatal(g)
				}
				for _, w := range g.Witnesses {
					if len(w.Inputs) != 3 || w.Inputs[0].Name != "q" || w.Inputs[1].Name != "count" || w.Inputs[2].Name != "office" {
						t.Fatal(w)
					}
					q := recordFields(t, w.Inputs[0].Value, "N", "From", "To", "Fast")
					if tc.fixed != "" && (q[0] != tc.fixed || w.Inputs[1].Value != tc.fixed) {
						t.Fatal(w)
					}
					results := w.Result.([]any)
					if len(results) != 2 {
						t.Fatal(w)
					}
					a := recordFields(t, results[0], "Copy", "Redirect", "Fee")
					copied := recordFields(t, a[0], "N", "From", "To", "Fast")
					ok := results[1].(bool)
					n, err := strconv.ParseInt(q[0].(string), 10, *d.Build.IntBits)
					valid := n > 0 && q[0] == w.Inputs[1].Value && q[1] == w.Inputs[2].Value
					if err != nil || (tc.line == 4) != (ok != valid) {
						t.Fatal(w, err)
					}
					if tc.name == "destination" && ok != (n > 0 && q[0] == w.Inputs[1].Value && q[2] == w.Inputs[2].Value) {
						t.Fatal(w)
					}
					if tc.name == "reject" && ok {
						t.Fatal(w)
					}
					if len(w.Branches) == 0 || w.Branches[0].Taken == ok || w.Branches[0].Pos != position(11, 5) {
						t.Fatal(w)
					}
					if !ok {
						fee := "0"
						if tc.name == "refusal" {
							fee = "1"
						}
						if w.ReturnPos != position(12, 3) || len(w.Branches) != 1 || !reflect.DeepEqual(copied, []any{"0", `""`, `""`, false}) || a[1] != false || a[2] != fee {
							t.Fatal(w)
						}
						continue
					}
					if w.ReturnPos != position(16, 2) || len(w.Branches) != 2 || w.Branches[1].Taken != q[3] || w.Branches[1].Pos != position(15, 5) {
						t.Fatal(w)
					}
					if tc.name == "copy" {
						q[0] = "0"
					}
					redirect := q[1] != q[2]
					if tc.name == "invert" {
						redirect = !redirect
					}
					fee := "0"
					if q[3].(bool) {
						fee = "5"
					}
					if tc.name == "priority" {
						fee = "4"
					}
					if tc.name == "ordinary" {
						fee = "1"
					}
					if !reflect.DeepEqual(q, copied) || a[1] != redirect || a[2] != fee {
						t.Fatal(w)
					}
				}
			})
		}
	}
}

// JSON decoded into any uses arrays of objects for nested records.
func recordFields(t *testing.T, v any, names ...string) []any {
	t.Helper()
	fields, ok := v.([]any)
	if !ok || len(fields) != len(names) {
		t.Fatal(v)
	}
	values := make([]any, len(fields))
	for i, x := range fields {
		field, ok := x.(map[string]any)
		if !ok || len(field) != 2 || field["name"] != names[i] || field["value"] == nil {
			t.Fatal(v)
		}
		values[i] = field["value"]
	}
	return values
}
