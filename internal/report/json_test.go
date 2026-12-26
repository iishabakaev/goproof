package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/verify"
)

func snapshot(t *testing.T, s Summary) string {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteJSON(&buf, s, run); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestJSONExample(t *testing.T) {
	in := collect(t, map[string]string{"p.go": `package p
type T int
func (*T) F() {}
//proof:ensures r == x
//proof:ensures r == x
func F(x int)(r int){return x}
`})
	in.Build.GoVersion = "go1.27.5"
	r := verify.Result{Function: in.Functions[1], Version: "5.4.1", Parameters: run.Parameters}
	for _, g := range r.Function.Goals {
		r.Goals = append(r.Goals, verify.Goal{Condition: g, Status: verify.Proven})
	}
	got := snapshot(t, Summarize(in, []verify.Result{r}))
	want, err := os.ReadFile("testdata/proven.json")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, want); err != nil || got != buf.String()+"\n" {
		t.Fatalf("v1 changed: %v\n%s", err, got)
	}
}

func TestJSONOrder(t *testing.T) {
	const src = `package p
//proof:ensures true
func F()(r int){return 1}
func G(){}
`
	in := collect(t, map[string]string{"a.go": src, "sub/b.go": src})
	for _, tc := range []struct {
		name, version string
		params        []string
		conflict      bool
	}{
		{"absent", "", nil, false},
		{"same", "a", run.Parameters, false},
		{"different version", "b", run.Parameters, true},
		{"different parameters", "a", []string{"-other"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var results []verify.Result
			for _, f := range in.Functions {
				if len(f.Goals) == 0 {
					continue
				}
				results = append(results, verify.Result{Function: f, Version: "a", Parameters: run.Parameters, Goals: []verify.Goal{{Condition: f.Goals[0], Status: verify.Proven}}})
			}
			results[1].Version, results[1].Parameters = tc.version, tc.params
			s := Summarize(in, results)
			before := snapshot(t, s)
			s.Load.Packages = slices.Clone(s.Load.Packages)
			slices.Reverse(s.Load.Packages)
			slices.Reverse(s.Functions)
			if after := snapshot(t, s); before != after {
				t.Fatalf("%s vs %s", before, after)
			}
			var d Document
			if err := json.Unmarshal([]byte(before), &d); err != nil {
				t.Fatal(err)
			}
			for _, p := range d.Packages {
				if (len(p.Functions[0].Diagnostics) > 0) != tc.conflict || len(p.Functions[1].Diagnostics) != 0 {
					t.Fatal(before)
				}
			}
			if !tc.conflict && (d.Solver.Version == nil || *d.Solver.Version != "a") {
				t.Fatal(before)
			}
		})
	}
}

func TestJSONPartial(t *testing.T) {
	in := collect(t, map[string]string{"p.go": `package p
//proof:ensures true
//proof:ensures true
func F()(r int){return 1}
//proof:requires true
`})
	in.Errors = []error{errors.New("driver failure")}
	in.Packages = append(in.Packages, loader.Package{Selected: []string{"/tmp/broken.go"}, Errors: []error{errors.New("bad package")}})
	f := in.Functions[0]
	g := verify.Goal{Condition: f.Goals[1], Status: verify.Unknown, Reason: errors.New("open path"),
		Issues: []verify.PathIssue{{PathIndex: 0, ReturnPos: f.Package.FileSet.PositionFor(f.Decl.Body.List[0].Pos(), false), Status: verify.Unknown, Reason: errors.New("path failure")}}}
	r := verify.Result{Function: f, Goals: []verify.Goal{g}, Errors: []error{errors.New("function failure")}}
	s := Summarize(in, []verify.Result{r, r})
	out := snapshot(t, s)
	contains(t, out, "driver failure", "/tmp/broken.go", "bad package", "function failure", "duplicate verification", "missing result", "open path", "path failure", `"pathIndex":0,"status":"Unknown"`)
	var d Document
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatal(err)
	}
	p := d.Packages[1]
	gs := p.Functions[0].Goals
	if !d.Incomplete || d.Status != Error || len(p.Diagnostics) != 1 || gs[0].Status != Error || gs[1].Status != Unknown || d.Counts.Open != 1 || d.Counts.ByStatus[Error] != 1 {
		t.Fatal(out)
	}
}

func TestJSONValues(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		bits int
		want any
	}{
		{math.MinInt64, 64, "-9223372036854775808"}, {math.MaxInt64, 64, "9223372036854775807"},
		{math.MinInt32, 32, "-2147483648"}, {math.MaxInt32 + 1, 32, nil}, {math.MinInt32 - 1, 32, nil}, {0, 32, "0"},
	} {
		if got, err := jsonValue(concrete.Integer(tc.n), tc.bits); got != tc.want || (err != nil) != (tc.want == nil) {
			t.Errorf("%+v: %v %v", tc, got, err)
		}
	}
}
