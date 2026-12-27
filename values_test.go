package goproof_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func TestByteStringWitness(t *testing.T) {
	requireSolver(t)
	const src = `package demo
import ref "example.org/demo/keys"
//line virtual.go:99
//proof:requires x.Data == ref.Binary && x.Label == "a  b" && blank == ""
//proof:ensures r == x.Data
//proof:ensures r == "\ufffd"
func Read(x ref.Item, blank string)(r ref.Key){
 if x.Label == "a  b" {return x.Data}
 return ""
}
`
	cfg := module(t, strings.ReplaceAll(src, "\n", "\r\n"))
	dir := filepath.Join(cfg.Dir, "keys")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const types = `package keys
type Key string
const Binary Key=" \xff\x00\n\t\\\"  "
type Item struct{ Data Key; Label string }
`
	if err := os.WriteFile(filepath.Join(dir, "keys.go"), []byte(types), 0644); err != nil {
		t.Fatal(err)
	}
	doc, err := goproof.Check(t.Context(), cfg, ".")
	if err != nil || doc.Status != report.Violated || doc.Incomplete || len(doc.Packages) != 1 {
		t.Fatal(doc, err)
	}
	fn := doc.Packages[0].Functions[0]
	if fn.Goals[0].Status != report.Proven || fn.Goals[1].Status != report.Violated || len(fn.Goals[1].Witnesses) != 1 || !fn.ExternalConstants {
		t.Fatal(fn)
	}
	const original = " \xff\x00\n\t\\\"  "
	quoted := strconv.Quote(original)
	w := fn.Goals[1].Witnesses[0]
	fields, ok := w.Inputs[0].Value.([]report.Input)
	if !ok || len(fields) != 2 || fields[0].Name != "Data" || fields[0].Value != quoted || fields[1].Value != `"a  b"` ||
		w.Inputs[1].Value != `""` || w.Result != quoted || len(w.Branches) != 1 || !w.Branches[0].Taken ||
		w.Branches[0].Expr != `x.Label == "a  b"` || w.ReturnPos.Line != 8 || fn.Goals[1].Pos.Line != 6 {
		t.Fatal(w)
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var decoded report.Document
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	wire := decoded.Packages[0].Functions[0].Goals[1].Witnesses[0]
	first := wire.Inputs[0].Value.([]any)[0].(map[string]any)
	for _, v := range []any{first["value"], wire.Result} {
		if actual, err := strconv.Unquote(v.(string)); err != nil || actual != original {
			t.Fatalf("round trip %q: %v", actual, err)
		}
	}

	a := goproof.NewAnalyzer(goproof.DefaultTimeout)
	roots, err := packages.Load(&packages.Config{Dir: cfg.Dir, Env: cfg.Env, Mode: packages.LoadSyntax}, ".")
	if err != nil || len(roots) != 1 || roots[0].IllTyped {
		t.Fatal(roots, err)
	}
	p := roots[0]
	var ds []analysis.Diagnostic
	pass := &analysis.Pass{Analyzer: a, Pkg: p.Types, Fset: p.Fset, Files: p.Syntax, TypesInfo: p.TypesInfo, TypesSizes: p.TypesSizes,
		ReadFile: os.ReadFile, Report: func(d analysis.Diagnostic) { ds = append(ds, d) }}
	if _, err := a.Run(pass); err != nil || len(ds) != 1 {
		t.Fatal(ds, err)
	}
	pos := p.Fset.PositionFor(ds[0].Pos, false)
	if pos.Line != 6 || pos.Column != 1 || filepath.Base(pos.Filename) != "demo.go" || strings.ContainsAny(ds[0].Message, "\r\n") {
		t.Fatal(pos, ds)
	}
	for _, s := range []string{"Violated demo.Read", "x={Data: " + quoted, `Label: "a  b"} blank=""`, `(x.Label == "a  b")=true`, "r=" + quoted, "demo.go:6:1", "demo.go:8:24"} {
		if !strings.Contains(ds[0].Message, s) {
			t.Fatalf("missing %q in %s", s, ds[0].Message)
		}
	}
	pass.Report = nil
	if _, err := a.Run(pass); err == nil {
		t.Fatal("missing diagnostic sink")
	}
}

func TestStructuredResults(t *testing.T) {
	requireSolver(t)
	const src = `package demo
import k "example.org/demo/keys"
//line fake.go:90
//proof:requires x.Code == k.Raw
//proof:ensures r.Original.Code == x.Code && r.Tag == "" && ok
//proof:ensures !ok
func Copy(x k.Item)(r k.Record,ok bool){
 var v k.Item = x
 if old:=v.Code; old==k.Raw {
  x.Code=""
  r,ok=k.Record{Original:v},true
 }
 return
}
//proof:ensures false
func Empty()(r k.Empty){return}
`
	cfg := module(t, src)
	if err := os.Mkdir(filepath.Join(cfg.Dir, "keys"), 0755); err != nil {
		t.Fatal(err)
	}
	const defs = `package keys
type Code string
const Raw Code="\xff"
type Item struct{Code Code}
type Record struct{Original Item; Tag string}
type Empty struct{}
`
	if err := os.WriteFile(filepath.Join(cfg.Dir, "keys", "key.go"), []byte(defs), 0644); err != nil {
		t.Fatal(err)
	}
	for _, arch := range []string{"386", "amd64"} {
		cfg.Env = append(cfg.Env, "GOOS=linux", "GOARCH="+arch)
		doc, err := goproof.Check(t.Context(), cfg, ".")
		if err != nil || doc.Status != report.Violated || doc.Counts.ByStatus[report.Proven] != 1 || doc.Counts.ByStatus[report.Violated] != 2 || doc.Incomplete {
			t.Fatal(doc, err)
		}
		f, empty := doc.Packages[0].Functions[0], doc.Packages[0].Functions[1]
		sig := []report.Parameter{{Name: "r", Type: "example.org/demo/keys.Record"}, {Name: "ok", Type: "bool"}}
		if !f.ExternalConstants || !reflect.DeepEqual(f.Signature.Results, sig) || f.Goals[0].Status != report.Proven || len(f.Goals[1].Witnesses) != 1 {
			t.Fatal(f)
		}
		w := f.Goals[1].Witnesses[0]
		item := []report.Input{{Name: "Code", Value: `"\xff"`}}
		want := []any{[]report.Input{{Name: "Original", Value: item}, {Name: "Tag", Value: `""`}}, true}
		if !reflect.DeepEqual(w.Result, want) || !reflect.DeepEqual(w.Inputs[0].Value, item) || len(w.Branches) != 1 || !w.Branches[0].Taken || w.Branches[0].Pos.Line != 9 || w.ReturnPos.Line != 13 || f.Goals[1].Pos.Line != 6 {
			t.Fatal(w)
		}
		if empty.Signature.Result.Name != "r" || empty.Signature.Results != nil || !reflect.DeepEqual(empty.Goals[0].Witnesses[0].Result, []report.Input{}) {
			t.Fatal(empty)
		}
		encoded, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var wire report.Document
		if err := json.Unmarshal(encoded, &wire); err != nil {
			t.Fatal(err)
		}
		decoded := wire.Packages[0].Functions[0]
		if !reflect.DeepEqual(decoded.Signature, f.Signature) {
			t.Fatal(decoded)
		}
		fields := decoded.Goals[1].Witnesses[0].Result.([]any)[0].([]any)
		quoted := fields[0].(map[string]any)["value"].([]any)[0].(map[string]any)["value"].(string)
		if v, err := strconv.Unquote(quoted); err != nil || v != "\xff" {
			t.Fatal(quoted, err)
		}
	}
	roots, err := packages.Load(&packages.Config{Dir: cfg.Dir, Env: cfg.Env, Mode: packages.LoadSyntax}, ".")
	if err != nil || len(roots) != 1 || roots[0].IllTyped {
		t.Fatal(roots, err)
	}
	p := roots[0]
	a := goproof.NewAnalyzer(goproof.DefaultTimeout)
	var ds []analysis.Diagnostic
	pass := &analysis.Pass{Analyzer: a, Pkg: p.Types, Fset: p.Fset, Files: p.Syntax, TypesInfo: p.TypesInfo, TypesSizes: p.TypesSizes, ReadFile: os.ReadFile, Report: func(d analysis.Diagnostic) { ds = append(ds, d) }}
	if _, err := a.Run(pass); err != nil || len(ds) != 2 {
		t.Fatal(ds, err)
	}
	if p.Fset.PositionFor(ds[0].Pos, false).Line != 6 || !strings.Contains(ds[1].Message, "r={}") {
		t.Fatal(ds)
	}
	for _, part := range []string{`x={Code: "\xff"}`, `(old==k.Raw)=true`, `r={Original: {Code: "\xff"}, Tag: ""} ok=true`, "demo.go:6:1", "demo.go:13:2"} {
		if !strings.Contains(ds[0].Message, part) {
			t.Fatalf("missing %q: %v", part, ds)
		}
	}
}
