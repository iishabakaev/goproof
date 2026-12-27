package goproof_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/packages"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func TestReadAPIAndAnalyzer(t *testing.T) {
	requireSolver(t)
	const src = `package demo
type Box struct{Items []int}
//line virtual.go:90
//proof:safe
//proof:ensures r==(я!=nil && len(я.Items)>0 && я.Items[0]>0)
func Present(я *Box)(r bool){return я!=nil && len(я.Items)>0 && Head(я.Items)>0}
//proof:requires len(s)>0
//proof:ensures true
func Head(s []int)(n int){return s[0]}
`
	a := goproof.NewAnalyzer(goproof.DefaultTimeout)
	for _, arch := range []string{"386", "amd64"} {
		cfg := module(t, src)
		cfg.Env = append(cfg.Env, "GOOS=linux", "GOARCH="+arch)
		for _, tc := range []struct {
			name, old, new string
			status         report.Status
			diagnostics    int
		}{
			{"cold", "", "", report.Proven, 0},
			{"body", "return s[0]", "return -1", report.Violated, 1},
			{"call", "requires len(s)>0", "requires len(s)>1", report.Unknown, 2},
			{"guard", "return я!=nil && ", "return ", report.Violated, 2},
			{"goal", "r==(я!=nil && ", "r==(", report.Violated, 1},
			{"requires", "requires len(s)>0", "requires s[0]>0", report.Invalid, 3},
			{"warm", "", "", report.Proven, 0},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				data := strings.ReplaceAll(strings.Replace(src, tc.old, tc.new, 1), "\n", "\r\n")
				if err := os.WriteFile(filepath.Join(cfg.Dir, "demo.go"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
				d, err := goproof.Check(t.Context(), cfg, ".")
				if err != nil || d.Status != tc.status || d.Proven() != (tc.status == report.Proven) || d.Schema != 1 || d.Counts.Goals != 3 {
					t.Fatal(d, err)
				}
				fn := d.Packages[0].Functions[0]
				if fn.Goals[0].Kind != "safe" || fn.Goals[1].Kind != "" || fn.Goals[1].Pos.Line != 5 || fn.Goals[0].Pos.Line != 4 {
					t.Fatal(fn)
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
				if _, err := a.Run(pass); err != nil || len(messages) != tc.diagnostics {
					t.Fatal(messages, err)
				}
				switch tc.name {
				case "guard", "goal":
					w := fn.Goals[1].Witnesses[0]
					at, phase := report.Position{File: "demo.go", Line: 6, Byte: len("func Present(я *Box)(r bool){return len(я.") + 1}, "body"
					if tc.name == "goal" {
						at, phase = report.Position{File: "demo.go", Line: 5, Byte: len("//proof:ensures r==(len(я.") + 1}, "ensures"
						if w.ReturnPos.Line != 6 || w.Result != false || fn.Goals[0].Status != report.Proven {
							t.Fatal(w)
						}
					} else if w.ReturnPos.Line != 0 || w.Result != nil || fn.Goals[0].Status != report.Violated {
						t.Fatal(w)
					}
					if w.Failure == nil || w.Failure.Kind != "nilDereference" || w.Failure.Phase != phase || w.Failure.Pos != at {
						t.Fatal(w)
					}
					for _, message := range messages {
						if !strings.Contains(message, "я=nil") || !strings.Contains(message, "nil pointer dereference") || !strings.Contains(message, "Violated demo.Present") || strings.Contains(message, "virtual.go") {
							t.Fatal(messages)
						}
					}
				case "body":
					w := fn.Goals[1].Witnesses[0]
					box := w.Inputs[0].Value.(map[string]any)["pointee"].([]report.Input)
					items := box[0].Value.(map[string]any)["elements"].([]report.Input)
					if len(items) != 1 || items[0].Name != "0" || w.Result != false || w.Failure != nil || !strings.Contains(messages[0], "r=false") {
						t.Fatal(w, messages)
					}
				case "call":
					if !strings.Contains(messages[0], "call Head: requires len(s)>1") || fn.Status != report.Unknown {
						t.Fatal(messages)
					}
				case "requires":
					if d.Packages[0].Functions[1].Status != report.Invalid || !strings.Contains(strings.Join(messages, " "), "demo.go:7:19 Invalid demo.Head") {
						t.Fatal(messages)
					}
				}
			})
		}
	}
}
