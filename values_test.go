package goproof_test

import (
	"encoding/json"
	"os"
	"path/filepath"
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
