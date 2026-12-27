package goproof_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func TestCallBuildSelection(t *testing.T) {
	requireSolver(t)
	cfg := module(t, `package demo
//proof:ensures r == 32
func Width()(r int){return bits()}
`)
	for arch, value := range map[string]string{"386": "32", "amd64": "64"} {
		src := "package demo\n//proof:ensures true\nfunc bits()(n int){return " + value + "}\n"
		if err := os.WriteFile(filepath.Join(cfg.Dir, "bits_"+arch+".go"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for arch, want := range map[string]report.Status{"386": report.Proven, "amd64": report.Violated} {
		cfg.Env = append(cfg.Env, "GOOS=linux", "GOARCH="+arch)
		d, err := goproof.Check(t.Context(), cfg, ".")
		if err != nil || d.Status != want || d.Counts.Goals != 2 || d.Packages[0].Functions[0].Pos.File != "bits_"+arch+".go" || d.Packages[0].Functions[1].Status != want {
			t.Fatal(d, err)
		}
	}
}

func TestCallAPIAndAnalyzer(t *testing.T) {
	requireSolver(t)
	const src = `package demo
//line virtual.go:901
//proof:ensures !ok || r == 7
func Root(я int)(r int,ok bool){
 if я<=0 {return 0,false}
 return (mid)(я)
}
//proof:ensures r == 7 && ok
func Direct()(r int,ok bool){return leaf(1)}
//proof:requires x > 0
//proof:ensures true
func mid(x int)(r int,ok bool){return leaf(x)}
`
	const helper = `package demo
//line imaginary.go:200
//proof:requires n > 0
//proof:ensures true
func leaf(n int)(r int,ok bool){
 if n>0 {return 7,true}
 return 0,false
}
`
	cfg := module(t, src)
	a := goproof.NewAnalyzer(goproof.DefaultTimeout)
	for _, arch := range []string{"386", "amd64"} {
		cfg.Env = append(cfg.Env, "GOOS=linux", "GOARCH="+arch)
		for _, test := range []struct {
			name, body string
			status     report.Status
		}{
			{"cold", helper, report.Proven},
			{"body", strings.Replace(helper, "return 7", "return 8", 1), report.Violated},
			{"requires", strings.Replace(helper, "n > 0", "n > 1", 1), report.Unknown},
			{"warm", helper, report.Proven},
		} {
			t.Run(arch+"/"+test.name, func(t *testing.T) {
				if err := os.WriteFile(filepath.Join(cfg.Dir, "z.go"), []byte(test.body), 0600); err != nil {
					t.Fatal(err)
				}
				doc, err := goproof.Check(t.Context(), cfg, ".")
				if err != nil || doc.Status != test.status || doc.Counts.Goals != 4 || len(doc.Packages) != 1 {
					t.Fatal(doc, err)
				}
				fs := doc.Packages[0].Functions
				for i, name := range []string{"Root", "Direct", "mid", "leaf"} {
					expected := test.status
					if i == 3 || (i == 2 && test.status == report.Violated) {
						expected = report.Proven
					}
					if fs[i].Name != name || fs[i].Status != expected || fs[i].ExternalConstants || len(fs[i].Signature.Results) != 2 {
						t.Fatal(fs[i])
					}
				}
				roots, err := packages.Load(&packages.Config{Dir: cfg.Dir, Env: cfg.Env, Mode: packages.LoadSyntax}, ".")
				if err != nil || len(roots) != 1 || roots[0].IllTyped {
					t.Fatal(roots, err)
				}
				p := roots[0]
				var messages []string
				pass := &analysis.Pass{Analyzer: a, Pkg: p.Types, Fset: p.Fset, Files: slices.Clone(p.Syntax), TypesInfo: p.TypesInfo, TypesSizes: p.TypesSizes, ReadFile: os.ReadFile,
					Report: func(d analysis.Diagnostic) {
						pos := p.Fset.PositionFor(d.Pos, false)
						pos.Filename = filepath.Base(pos.Filename)
						messages = append(messages, pos.String()+" "+d.Message)
					}}
				if test.name != "cold" {
					slices.Reverse(pass.Files)
				}
				if _, err := a.Run(pass); err != nil {
					t.Fatal(err)
				}
				switch test.status {
				case report.Proven:
					if !doc.Proven() || len(messages) != 0 {
						t.Fatal(doc, messages)
					}
				case report.Violated:
					w := fs[0].Goals[0].Witnesses[0]
					if len(messages) != 2 || !reflect.DeepEqual(w.Result, []any{"8", true}) || len(w.Branches) != 1 || w.Branches[0].Taken ||
						w.Branches[0].Expr != "я<=0" || w.ReturnPos != (report.Position{File: "demo.go", Line: 6, Byte: 2}) || fs[0].Goals[0].Pos.Line != 3 {
						t.Fatal(w, messages)
					}
					for _, part := range []string{"demo.go:3:1 Violated demo.Root", "(я<=0)=false r=8 ok=true", "demo.go:6:2"} {
						if !strings.Contains(messages[0], part) {
							t.Fatal(messages)
						}
					}
				case report.Unknown:
					if len(messages) != 3 || !strings.HasPrefix(messages[0], "demo.go:6:9 Unknown demo.Root") ||
						!strings.Contains(messages[1], "call leaf: requires n > 1") || !strings.Contains(messages[1], "z.go:3:1") ||
						!strings.Contains(messages[2], "Unknown demo.mid") {
						t.Fatal(messages)
					}
				}
			})
		}
	}
}
