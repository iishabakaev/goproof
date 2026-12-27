package report

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func compareFixture(t *testing.T) Document {
	t.Helper()
	data, err := os.ReadFile("testdata/proven.json")
	if err != nil {
		t.Fatal(err)
	}
	var d Document
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func compareData(t *testing.T, d Document) []byte {
	t.Helper()
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func expectComparison(t *testing.T, base, head []byte, code int, want ...string) {
	t.Helper()
	msg, got := Compare(base, head)
	if got != code {
		t.Fatalf("exit %d, want %d: %s", got, code, msg)
	}
	for _, part := range want {
		if !strings.Contains(msg, part) {
			t.Errorf("missing %q in %s", part, msg)
		}
	}
}

func TestCompareStrictInput(t *testing.T) {
	base := compareData(t, compareFixture(t))
	expectComparison(t, base, base, 0, "scope unchanged")
	t.Run("UTF16", func(t *testing.T) {
		d := compareFixture(t)
		f := &d.Packages[0].Functions[1]
		f.Signature.Inputs[0].Type, f.Signature.Result.Type = "string", "string"
		f.Goals[0].Expr = `r == "�"`
		valid := compareData(t, d)
		replace := func(text string) []byte {
			return []byte(strings.Replace(string(valid), "�", text, 1))
		}
		for _, bad := range []string{`\ud800`, `\udbff`, `\uDC00`, `\uDfff`, `\ud800\ud800`,
			`\udc00\ud800`, `\ud800x\udc00`, `\ud800\u0041`, `\ud800\\udc00`, `\ud800\udc00\udc00`} {
			t.Run(bad, func(t *testing.T) {
				expectComparison(t, valid, replace(bad), 3, "HEAD:", "surrogate")
				expectComparison(t, replace(bad), valid, 3, "BASE:", "surrogate")
			})
		}
		expectComparison(t, valid, replace(`\ufffd`), 0)
		expectComparison(t, replace("😀"), replace(`\uD83d\ude00`), 0)
		expectComparison(t, replace("\U00010000\U0010ffff"), replace(`\ud800\udc00\uDBFF\uDFFF`), 0)
		// In a Go raw string these are six literal characters. JSON
		// escapes the backslash, so there is no UTF-16 escape to validate.
		f.Goals[0].Expr = "r == `\\ud800`"
		escaped := compareData(t, d)
		expectComparison(t, escaped, escaped, 0)
		expectComparison(t, valid, escaped, 1, "ensures")
	})
	for _, tc := range []struct{ old, now string }{
		{`"schema":1`, `"schema":2`},
		{`"schema":1`, `"schema":1,"schema":1`},
		{`"open":0`, `"open":0,"\u006fpen":0`},
		{`"byte":1`, `"Byte":1`},
		{`"cgo":false`, `"cgo":false,"other":0`},
		{`"cgo":false,`, ""},
		{`"incomplete":false`, `"incomplete":null`},
		{`"open":0`, `"open":"0"`},
		{`"signature":null,`, ""},
		{`"receiver":"*T"`, `"receiver":""`},
		{`"signature":null`, `"signature":null,"externalConstants":false`},
		{`"signature":null`, `"signature":null,"externalConstants":true`},
		{`"signature":null`, `"signature":null,"builtinBooleans":true`},
		{`"signature":{`, `"builtinBooleans":true,"signature":{`},
		{`"signature":{`, `"builtinBooleans":false,"signature":{`},
		{`"version":"5.4.1"`, `"version":null`},
		{`"version":"5.4.1"`, `"version":"unknown"`},
		{`"budget":"1s"`, `"budget":"0s"`},
		{`"parameters":["-in","-smt2"]`, `"parameters":[]`},
		{`"go":"go1.27.5"`, `"go":""`},
		{`"intBits":32`, `"intBits":64`},
		{`"tags":["z","a"]`, `"tags":null`},
		{`"diagnostics":[]`, `"diagnostics":[{}]`},
		{`"witnesses":[]`, `"witnesses":[{}]`},
		{`"incomplete":false`, `"incomplete":true`},
		{`"open":0`, `"open":1`},
		{`"Unknown":0,`, ""},
		{`"Proven":2`, `"Proven":1`},
		{`"annotated":1`, `"annotated":0`},
		{`"files":["p.go"]`, `"files":["p.go","p.go"]`},
		{`"files":["p.go"]`, `"files":["../p.go"]`},
		{`"line":4`, `"line":5`},
		{`"line":4`, `"line":7`},
		{`"byte":1`, `"byte":0`},
		{`"file":"p.go"`, `"file":"q.go"`},
		{`"name":"x"`, `"name":"r"`},
		{`"type":"int"`, `"type":"uint"`},
		{`"receiver":"*T",`, ""},
		{`"status":"Skipped"`, `"status":"Proven"`},
		{`"requires":[]`, `"requires":[{}]`},
		{"r == x", "r == x;"},
		{"r == x", "r == y"},
		{"r == x", "r == true"},
		{"r == x", "r == x--x"},
		{"r == x", "r == x // comment"},
		{"r == x", "r == ("},
		{"dev", "\xff"},
	} {
		t.Run(tc.now, func(t *testing.T) {
			bad := []byte(strings.Replace(string(base), tc.old, tc.now, 1))
			expectComparison(t, base, bad, 3, "HEAD:")
			expectComparison(t, bad, base, 3, "BASE:")
		})
	}
	expectComparison(t, base, append(slices.Clone(base), base...), 3, "HEAD:")
	for _, status := range []Status{NoTargets, Violated, Unknown, Invalid, Error} {
		d := compareFixture(t)
		d.GoProof = "different"
		d.Status = status
		expectComparison(t, base, compareData(t, d), 3, string(status))
		d.Status = Proven
		f := &d.Packages[0].Functions[1]
		f.Status = status
		expectComparison(t, base, compareData(t, d), 3, string(status))
		f.Status = Proven
		f.Goals[0].Status = status
		expectComparison(t, base, compareData(t, d), 3, string(status))
	}
}

func TestCompareBuiltinBooleans(t *testing.T) {
	d := compareFixture(t)
	version := d.GoProof
	f := &d.Packages[0].Functions[1]
	f.Goals[0].Expr = `r == x && "true" != "false"`
	base := compareData(t, d)
	expectComparison(t, base, base, 0)
	f.Goals[0].Expr = "r == x && (!false || true)"
	for _, v := range []string{"dev", "(devel)", "v1.0.0"} {
		d.GoProof = v
		f.BuiltinBooleans = false
		lost := compareData(t, d)
		f.BuiltinBooleans = true
		ok := compareData(t, d)
		expectComparison(t, ok, ok, 0)
		expectComparison(t, ok, lost, 3, "HEAD:", f.Goals[0].Expr, "builtinBooleans")
		expectComparison(t, lost, ok, 3, "BASE:", f.Goals[0].Expr, "builtinBooleans")
	}
	d.GoProof = version
	expectComparison(t, base, compareData(t, d), 1, "ensures", "false", "true")
}

func TestCompareConfiguration(t *testing.T) {
	d := compareFixture(t)
	d.Build.Patterns = []string{".", "./sub"}
	base := compareData(t, d)
	d.Build.Tags = []string{"a", "z", "a"}
	d.Build.Patterns = []string{"./sub", "."}
	expectComparison(t, base, compareData(t, d), 0)
	d.Packages[0].Path = "other"
	d.GoProof = "next"
	b := &d.Build
	*b.Go, *b.GOOS, *b.GOARCH, *b.IntBits, *b.Cgo, *b.GoFlags = "go1.27.6", "darwin", "arm64", 64, true, "-v"
	b.Tags, b.Patterns = []string{}, []string{"."}
	d.Solver.Name = "another"
	*d.Solver.Version = "5.4.1 - build hashcode abc"
	slices.Reverse(d.Solver.Parameters)
	d.Solver.Budget = "2s"
	expectComparison(t, base, compareData(t, d), 2, "goproof:", "build.go:", "build.goos:", "build.goarch:", "intBits: 32 -> 64", "cgo: false -> true", "goFlags:", "tags:", "patterns:", "solver.name:", "solver.version:", "5.4.1 - build hashcode abc", "parameters:", "budget:")
}

func TestCompareConditions(t *testing.T) {
	d := compareFixture(t)
	f := &d.Packages[0].Functions[1]
	f.Pos.Line = 10
	f.Requires = []JSONCondition{{Expr: "x >= 0", Pos: JSONPosition{File: "p.go", Line: 7, Byte: 1}}}
	f.Goals[0].Expr = "r == x - -0"
	base := compareData(t, d)
	f.Pos.Line++
	f.Goals[0].Expr = "r==x-\t-0"
	f.Goals[0].Pos.Byte = 9
	slices.Reverse(f.Goals)
	expectComparison(t, base, compareData(t, d), 0)
	f.Goals[1].Expr = "r==x"
	duplicate := compareData(t, d)
	expectComparison(t, base, duplicate, 1, "sample.F ensures -", "r == x - -0 (1 -> 0)", "r==x (1 -> 2)")
	expectComparison(t, duplicate, base, 1, "(2 -> 1)", "(0 -> 1)")
	f.Goals = f.Goals[:1]
	d.Counts.Goals = 1
	d.Counts.ByStatus[Proven] = 1
	expectComparison(t, duplicate, compareData(t, d), 1, "(2 -> 1)")
	expectComparison(t, base, compareData(t, d), 1, "(1 -> 0)")
	f.Requires[0].Expr = "x == 0"
	expectComparison(t, base, compareData(t, d), 1, "F requires -", "x >= 0", "F requires +", "x == 0")
	f.Requires[0].Expr = "r == 0"
	expectComparison(t, base, compareData(t, d), 3, "requires")
}

func TestCompareDeclarations(t *testing.T) {
	d := compareFixture(t)
	base := compareData(t, d)
	p := &d.Packages[0]
	f := &p.Functions[1]
	f.Signature.Inputs = append(f.Signature.Inputs, JSONParameter{Name: "flag", Type: "bool"})
	expectComparison(t, base, compareData(t, d), 1, "F signature", "flag bool")
	f.Signature.Inputs = f.Signature.Inputs[:1]
	p.Files = []string{"q.go"}
	for i := range p.Functions {
		p.Functions[i].Pos.File = "q.go"
	}
	for i := range f.Goals {
		f.Goals[i].Pos.File = "q.go"
	}
	expectComparison(t, base, compareData(t, d), 1, "file removed p.go", "file added q.go", "F moved")
	f.Goals[0].Pos.File = "p.go"
	p.Files = append(p.Files, "p.go")
	expectComparison(t, base, compareData(t, d), 3, "position")

	d = compareFixture(t)
	sub := compareFixture(t).Packages[0]
	sub.Path += "/sub"
	d.Packages = append(d.Packages, sub)
	d.Counts = JSONCounts{Functions: 4, Annotated: 2, Skipped: 2, Goals: 4, ByStatus: d.Counts.ByStatus}
	d.Counts.ByStatus[Proven] = 4
	pair := compareData(t, d)
	slices.Reverse(d.Packages)
	expectComparison(t, pair, compareData(t, d), 0)
	d.Packages[0].Path = "example.org/new"
	expectComparison(t, pair, compareData(t, d), 1, "sample/sub package removed", "sample/sub.F function removed", "new.F function added")
	d.Packages[0].Path = d.Packages[1].Path
	expectComparison(t, pair, compareData(t, d), 3, "duplicate package")
	d.Packages[0].Path = sub.Path
	p = &d.Packages[1]
	p.Functions = p.Functions[:1]
	d.Counts.Functions--
	d.Counts.Annotated--
	d.Counts.Goals = 2
	d.Counts.ByStatus[Proven] = 2
	removed := compareData(t, d)
	expectComparison(t, pair, removed, 1, "sample.F function removed")
	extra := p.Functions[0]
	extra.Pos.Line = 8
	extra.Receiver = "T"
	p.Functions = append(p.Functions, extra)
	d.Counts.Functions++
	d.Counts.Skipped++
	expectComparison(t, pair, compareData(t, d), 3, "duplicate method")
	p.Functions[1].Receiver = "*Other[A, B]"
	expectComparison(t, removed, compareData(t, d), 0)
	p.Functions[1].Receiver = ""
	expectComparison(t, removed, compareData(t, d), 0)
	expectComparison(t, pair, compareData(t, d), 1, "sample.F Proven", "Skipped")
}

func TestCompareSpecialNames(t *testing.T) {
	d := compareFixture(t)
	p := &d.Packages[0]
	p.Functions[1].Name = "_"
	base := compareData(t, d)
	expectComparison(t, base, base, 0)
	skipped := p.Functions[0]
	skipped.Name = "init"
	skipped.Receiver = ""
	for _, line := range []int{9, 10} {
		skipped.Pos.Line = line
		p.Functions = append(p.Functions, skipped)
		d.Counts.Functions++
		d.Counts.Skipped++
	}
	expectComparison(t, base, compareData(t, d), 0)
	p.Functions[2].Name = "_"
	expectComparison(t, base, compareData(t, d), 3, "duplicate function")
	p.Functions[2].Name = "Normal"
	p.Functions[2].Pos = JSONPosition{File: "p.go", Line: 5, Byte: 15}
	expectComparison(t, base, compareData(t, d), 3, "position")
}

func TestCompareEmptyScope(t *testing.T) {
	d := compareFixture(t)
	base := compareData(t, d)
	d.Packages[0].Functions = d.Packages[0].Functions[:1]
	d.Counts = JSONCounts{Functions: 1, Skipped: 1, ByStatus: d.Counts.ByStatus}
	d.Counts.ByStatus[Proven] = 0
	expectComparison(t, base, compareData(t, d), 3, "no goals")
}

func TestCompareDirectiveWhitespace(t *testing.T) {
	d := compareFixture(t)
	f := &d.Packages[0].Functions[1]
	f.Pos.Line = 7
	f.Requires = []JSONCondition{{Expr: "x >= 0", Pos: JSONPosition{File: "p.go", Line: 6, Byte: 1}}}
	base := compareData(t, d)
	for kind, expr := range map[string]*string{"requires": &f.Requires[0].Expr, "ensures": &f.Goals[0].Expr} {
		t.Run(kind, func(t *testing.T) {
			original := *expr
			*expr = strings.ReplaceAll(original, " ", "\t")
			expectComparison(t, base, compareData(t, d), 0, "scope unchanged")
			*expr = strings.ReplaceAll(original, " ", "\r")
			bad := compareData(t, d)
			*expr = original
			expectComparison(t, base, bad, 3, "HEAD:", kind)
			expectComparison(t, bad, base, 3, "BASE:", kind)
		})
	}
}

func TestCompareEmptyTag(t *testing.T) {
	d := compareFixture(t)
	d.Build.Tags = []string{"demo", ""}
	base := compareData(t, d)
	expectComparison(t, base, base, 0, "scope unchanged")
	d.Build.Tags = []string{"", "demo", ""}
	expectComparison(t, base, compareData(t, d), 0)
	d.Build.Tags = []string{"demo"}
	expectComparison(t, base, compareData(t, d), 2, "build.tags")
	for _, replacement := range []string{"", `"tags":null,`, `"tags":[null],`, `"tags":[1],`, `"tags":"demo",`} {
		bad := strings.Replace(string(base), `"tags":["demo",""],`, replacement, 1)
		expectComparison(t, base, []byte(bad), 3, "HEAD:")
	}
}

func TestCompareResultForms(t *testing.T) {
	base := compareData(t, compareFixture(t))
	const single = `"result":{"name":"r","type":"int"}`
	const pair = `"results":[{"name":"r","type":"int"},{"name":"ok","type":"bool"}]`
	edit := func(replacement string) []byte { return []byte(strings.Replace(string(base), single, replacement, 1)) }
	tuple := edit(pair)
	expectComparison(t, base, tuple, 1, "signature", "ok bool")
	expectComparison(t, tuple, tuple, 0)
	for _, bad := range []string{
		single + "," + pair, `"results":[]`, `"results":null`, `"results":[{"name":"r","type":"int"}]`,
		strings.Replace(pair, `"ok"`, `"x"`, 1), strings.Replace(pair, `"ok"`, `"_"`, 1),
		strings.Replace(pair, `"ok"`, `"r"`, 1), strings.Replace(pair, `"bool"`, `"uint8"`, 1),
		strings.Replace(pair, `"type":"bool"`, `"extra":"bool"`, 1), strings.Replace(pair, `"type":"bool"`, `"type":false`, 1),
	} {
		expectComparison(t, tuple, edit(bad), 3, "HEAD:")
	}
	expectComparison(t, tuple, []byte(strings.Replace(string(base), ","+single, "", 1)), 3, "result")
	d := compareFixture(t)
	f := &d.Packages[0].Functions[1]
	f.Signature.Results = []JSONParameter{f.Signature.Result, {Name: "ok", Type: "bool"}}
	f.Signature.Result = JSONParameter{}
	f.Goals[0].Expr = "ok"
	valid := compareData(t, d)
	expectComparison(t, valid, valid, 0)
	f.Pos.Line = 10
	f.Requires = []JSONCondition{{Expr: "ok", Pos: JSONPosition{File: "p.go", Line: 7, Byte: 1}}}
	expectComparison(t, valid, compareData(t, d), 3, "unavailable in requires")
}
