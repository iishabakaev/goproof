package witness

import (
	"context"
	"go/ast"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/targets"
)

func load(t *testing.T, arch, src string) targets.Function {
	t.Helper()
	dir := t.TempDir()
	for name, data := range map[string]string{"go.mod": "module example.org\ngo 1.26.0\n", "f.go": src} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOFLAGS=", "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOWORK=off")}
	r := targets.Collect(loader.Load(t.Context(), cfg, "."))
	if r.Incomplete() || len(r.Functions) != 1 || r.Functions[0].Status != targets.Ready {
		t.Fatalf("%+v", r)
	}
	return r.Functions[0]
}

func reject(t *testing.T, f targets.Function, c Candidate) {
	t.Helper()
	for model, want := range map[Model]Status{Exact: Error, Approximate: Unknown} {
		got := Check(t.Context(), f, c, model)
		if got.Status != want || got.Witness != nil || got.Reason == nil {
			t.Fatalf("model %v: %+v, want %s and reason", model, got, want)
		}
	}
}

func TestAllocate(t *testing.T) {
	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.Replace(string(data), "return used\n", "return used + amount\n", 1)
	f := load(t, "386", src)
	list := f.Decl.Body.List
	stmt := list[0].(*ast.IfStmt)
	branch := paths.Branch{Cond: stmt.Cond, Taken: true}
	n := concrete.Integer
	c := Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{n(8), n(10), n(5)}, Results: []concrete.Value{n(13)},
		Path: paths.Path{Steps: []ast.Stmt{stmt}, Branches: []paths.Branch{branch}, Return: stmt.Body.List[0].(*ast.ReturnStmt)}}
	for _, model := range []Model{Exact, Approximate} {
		got := Check(t.Context(), f, c, model)
		w := got.Witness
		if got.Status != Violated || got.Reason != nil || w == nil {
			t.Fatalf("%+v", got)
		}
		if w.Goal != c.Goal || w.Goal.Function != "Allocate" || w.Condition != "result <= limit" ||
			w.ConditionPos.Filename != f.Package.Files[0].Name || w.ReturnPos.Filename != w.ConditionPos.Filename ||
			w.ConditionPos.Line != 8 || w.ConditionPos.Column != 1 || w.ReturnPos.Line != 14 || w.ReturnPos.Column != 3 ||
			w.Path.Return != c.Path.Return || !slices.Equal(w.Path.Branches, c.Path.Branches) || w.Results[0].Value != n(13) ||
			!reflect.DeepEqual(w.Inputs, []Input{{Name: "used", Value: n(8)}, {Name: "limit", Value: n(10)}, {Name: "amount", Value: n(5)}}) {
			t.Fatalf("%+v", w)
		}
	}
	for name, change := range map[string]func(*Candidate){
		"missing":       func(x *Candidate) { x.Inputs = x.Inputs[:2] },
		"extra":         func(x *Candidate) { x.Inputs = append(x.Inputs, n(0)) },
		"type":          func(x *Candidate) { x.Inputs[0] = concrete.Boolean(true) },
		"unsigned":      func(x *Candidate) { x.Inputs[0] = n(math.MaxUint32) },
		"below minimum": func(x *Candidate) { x.Inputs[1] = n(math.MinInt32 - 1) },
		"changed input": func(x *Candidate) { x.Inputs[2] = n(2) },
		"condition":     func(x *Candidate) { x.Path.Branches[0].Cond = &ast.Ident{} },
		"polarity":      func(x *Candidate) { x.Path.Branches[0].Taken = false },
		"short":         func(x *Candidate) { x.Path.Branches = nil },
		"long":          func(x *Candidate) { x.Path.Branches = append(x.Path.Branches, branch) },
		"return":        func(x *Candidate) { x.Path.Return = list[1].(*ast.ReturnStmt) },
		"result":        func(x *Candidate) { x.Results[0] = n(8) },
		"true goal":     func(x *Candidate) { x.Goal = f.Goals[1].Key },
		"foreign":       func(x *Candidate) { x.Goal.Package += "other" },
	} {
		t.Run(name, func(t *testing.T) {
			x := c
			x.Inputs = slices.Clone(c.Inputs)
			x.Results = slices.Clone(c.Results)
			x.Path.Branches = slices.Clone(c.Path.Branches)
			change(&x)
			reject(t, f, x)
		})
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Time{})
	defer stop()
	for _, ctx := range []context.Context{cancelled, expired} {
		ctxErr := ctx.Err()
		got := Check(ctx, f, c, Exact)
		if got.Status != Unknown || got.Reason != ctxErr || got.Witness != nil {
			t.Fatal(got)
		}
	}
}

func TestRequiresAndOrder(t *testing.T) {
	f := load(t, "amd64", `package p
//line fake.go:100
//proof:requires a
//proof:requires b
//proof:requires c
//proof:ensures !r
func F(a,b,c,d bool)(r bool){
 if d {return false}
 if !d {return true}
 return false
}`)
	list := f.Decl.Body.List
	first, second := list[0].(*ast.IfStmt), list[1].(*ast.IfStmt)
	b := concrete.Boolean
	c := Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{b(true), b(true), b(true), b(false)}, Results: []concrete.Value{b(true)},
		Path: paths.Path{Steps: []ast.Stmt{first, second}, Branches: []paths.Branch{{Cond: first.Cond}, {Cond: second.Cond, Taken: true}}, Return: second.Body.List[0].(*ast.ReturnStmt)}}
	got := Check(t.Context(), f, c, Exact)
	if got.Status != Violated || got.Witness.ConditionPos.Line != 6 || got.Witness.ReturnPos.Line != 9 {
		t.Fatal(got)
	}
	for i := range 3 {
		c.Inputs[i] = b(false)
		reject(t, f, c)
		c.Inputs[i] = b(true)
	}
	slices.Reverse(c.Path.Branches)
	reject(t, f, c)
	if got.Witness.Inputs[0].Value != b(true) || got.Witness.Path.Branches[0].Cond != first.Cond {
		t.Fatal("candidate aliases witness")
	}
}

func TestSignedOverflow(t *testing.T) {
	for arch, max := range map[string]int64{"386": math.MaxInt32, "amd64": math.MaxInt64} {
		f := load(t, arch, `package p
//proof:ensures r == x + 1
func F(x int)(r int){return x+1}
`)
		c := Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{concrete.Integer(max)}, Results: []concrete.Value{concrete.Integer(-max - 1)},
			Path: paths.Path{Return: f.Decl.Body.List[0].(*ast.ReturnStmt)}}
		if got := Check(t.Context(), f, c, Exact); got.Status != Violated {
			t.Fatal(arch, got)
		}
		c.Results[0] = concrete.Integer(max)
		reject(t, f, c)
	}
}

func TestTupleReplay(t *testing.T) {
	f := load(t, "386", `package p
type V struct{X int; Extra string}
//line fake.go:400
//proof:requires x==2
//proof:ensures !ok
func F(x int)(r V, ok bool){
 if z:=x; z>0 {
  r=V{X:z}; x=0
  return r,true
 }
 return
}`)
	list := f.Decl.Body.List
	stmt := list[0].(*ast.IfStmt)
	c := Candidate{Goal: f.Goals[0].Key, Inputs: []concrete.Value{concrete.Integer(2)},
		Results: []concrete.Value{concrete.Integer(2), concrete.String(""), concrete.Boolean(true)},
		Path:    paths.Path{Steps: []ast.Stmt{stmt.Init, stmt, stmt.Body.List[0], stmt.Body.List[1]}, Branches: []paths.Branch{{Cond: stmt.Cond, Taken: true}}, Return: stmt.Body.List[2].(*ast.ReturnStmt)}}
	got := Check(t.Context(), f, c, Exact)
	if got.Status != Violated {
		t.Fatal(got)
	}
	w := got.Witness
	if w.ConditionPos.Line != 5 || w.ConditionPos.Column != 1 || w.ReturnPos.Line != 9 || w.ReturnPos.Column != 3 || w.Results[0].Name != "r" || w.Results[1].Name != "ok" {
		t.Fatal(w)
	}
	for _, change := range []func(*Candidate){
		func(x *Candidate) { x.Path.Steps = x.Path.Steps[:2] },
		func(x *Candidate) { x.Results = x.Results[:2] },
		func(x *Candidate) { x.Results = append(x.Results, concrete.Boolean(false)) },
		func(x *Candidate) { x.Results[1] = concrete.String("wrong") },
		func(x *Candidate) { x.Results[2] = concrete.Integer(1) },
		func(x *Candidate) { x.Results[2] = concrete.Boolean(false) },
		func(x *Candidate) { x.Path.Return = list[1].(*ast.ReturnStmt) },
		func(x *Candidate) { x.Path.Branches[0].Taken = false },
		func(x *Candidate) { x.Goal.Offset++ },
	} {
		x := c
		x.Results = slices.Clone(c.Results)
		x.Path.Branches = slices.Clone(c.Path.Branches)
		change(&x)
		reject(t, f, x)
	}
	c.Inputs[0] = concrete.Integer(0)
	c.Results[2] = concrete.Boolean(false)
	if w.Inputs[0].Value != concrete.Integer(2) || w.Results[1].Value != concrete.Boolean(true) {
		t.Fatal(w)
	}
}
