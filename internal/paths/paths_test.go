package paths

import (
	"context"
	"errors"
	"go/ast"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/targets"
)

func checked(t *testing.T, cfg loader.Config, pattern string) targets.Function {
	t.Helper()
	r := targets.Collect(loader.Load(t.Context(), cfg, pattern))
	if r.Incomplete() || len(r.Functions) != 1 || r.Functions[0].Status != targets.Ready {
		t.Fatalf("expected one ready function: %+v", r)
	}
	return r.Functions[0]
}

func collect(t *testing.T, f targets.Function, n int) []Path {
	t.Helper()
	var got []Path
	err := Walk(t.Context(), f, func(p Path) error {
		got = append(got, p)
		return nil
	})
	if err != nil || len(got) != n {
		t.Fatalf("got %d paths, want %d, error %v", len(got), n, err)
	}
	return got
}

func TestAllocate(t *testing.T) {
	f := checked(t, loader.Config{}, "../../examples/allocate")
	got := collect(t, f, 2)
	list := f.Decl.Body.List
	stmt := list[0].(*ast.IfStmt)
	file := f.Package.Files[0]
	fs := f.Package.FileSet
	start, end := fs.PositionFor(stmt.Cond.Pos(), false), fs.PositionFor(stmt.Cond.End(), false)
	if start.Line != 13 || string(file.Source[start.Offset:end.Offset]) != "amount > limit-used" {
		t.Fatalf("unexpected condition at %v", start)
	}
	for i, want := range []struct {
		ret       ast.Stmt
		taken     bool
		line, col int
		result    string
	}{{stmt.Body.List[0], true, 14, 3, "used"}, {list[1], false, 17, 2, "used + amount"}} {
		p := got[i]
		if !slices.Equal(p.Branches, []Branch{{stmt.Cond, want.taken}}) || p.Return != want.ret {
			t.Fatalf("path %d: %+v", i, p)
		}
		pos := fs.PositionFor(p.Return.Pos(), false)
		expr := p.Return.Results[0]
		src := file.Source[fs.PositionFor(expr.Pos(), false).Offset:fs.PositionFor(expr.End(), false).Offset]
		if pos.Line != want.line || pos.Column != want.col || string(src) != want.result {
			t.Fatalf("path %d: %s at %v", i, src, pos)
		}
	}
}

func TestNestedAndSequential(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.org\ngo 1.26.0\n"), 0644); err != nil {
		t.Fatal(err)
	}
	src := `package p
//proof:requires x >= 0
//proof:ensures r >= 0
func F(x int, a,b,c bool)(r int){
	{
		if x < 0 { return -1 } else if a {
			if b { { return 1 } }
		} else { {} }
	}
	if c { return 2 }
	return x
	return 3
}`
	if err := os.WriteFile(filepath.Join(dir, "p.go"), []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := loader.Config{Dir: dir, Env: append(os.Environ(), "GOWORK=off", "GOFLAGS=")}
	f := checked(t, cfg, ".")
	if len(f.Requires) != 1 {
		t.Fatal("missing precondition")
	}
	got := collect(t, f, 6)
	list := f.Decl.Body.List
	x := list[0].(*ast.BlockStmt).List[0].(*ast.IfStmt)
	a := x.Else.(*ast.IfStmt)
	b := a.Body.List[0].(*ast.IfStmt)
	c := list[1].(*ast.IfStmt)
	one := b.Body.List[0].(*ast.BlockStmt).List[0]
	two := c.Body.List[0]
	for i, want := range []struct {
		ret      ast.Stmt
		branches []Branch
	}{
		{x.Body.List[0], []Branch{{x.Cond, true}}},
		{one, []Branch{{x.Cond, false}, {a.Cond, true}, {b.Cond, true}}},
		{two, []Branch{{x.Cond, false}, {a.Cond, true}, {b.Cond, false}, {c.Cond, true}}},
		{list[2], []Branch{{x.Cond, false}, {a.Cond, true}, {b.Cond, false}, {c.Cond, false}}},
		{two, []Branch{{x.Cond, false}, {a.Cond, false}, {c.Cond, true}}},
		{list[2], []Branch{{x.Cond, false}, {a.Cond, false}, {c.Cond, false}}},
	} {
		if got[i].Return != want.ret || !slices.Equal(got[i].Branches, want.branches) {
			t.Fatalf("path %d: %+v, want %+v", i, got[i], want)
		}
	}
}

func body(stmts ...ast.Stmt) targets.Function {
	return targets.Function{Status: targets.Ready, Decl: &ast.FuncDecl{Body: &ast.BlockStmt{List: stmts}}}
}

func TestInvalidTree(t *testing.T) {
	for name, f := range map[string]targets.Function{
		"not ready":                 {Status: targets.Unknown, Decl: body(&ast.ReturnStmt{Results: []ast.Expr{ast.NewIdent("x")}}).Decl},
		"no exits":                  body(),
		"unsupported before return": body(&ast.IncDecStmt{}, &ast.ReturnStmt{}),
		"unexpected":                body(&ast.ForStmt{}),
		"unchecked range":           body(&ast.RangeStmt{}, &ast.ReturnStmt{}),
		"incomplete if":             body(&ast.IfStmt{}),
	} {
		t.Run(name, func(t *testing.T) {
			err := Walk(t.Context(), f, func(Path) error { t.Fatal("unexpected path"); return nil })
			if err == nil {
				t.Fatal("expected internal error")
			}
		})
	}
}

func TestStop(t *testing.T) {
	ret := &ast.ReturnStmt{Results: []ast.Expr{ast.NewIdent("x")}}
	f := body(&ast.IfStmt{Cond: ast.NewIdent("a"), Body: &ast.BlockStmt{}}, ret)
	expired, stop := context.WithDeadline(t.Context(), time.Time{})
	defer stop()
	if err := Walk(expired, f, func(Path) error { t.Fatal("visited after deadline"); return nil }); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	err := Walk(ctx, f, func(Path) error { calls++; cancel(); return nil })
	if err != context.Canceled || calls != 1 {
		t.Fatalf("calls %d, error %v", calls, err)
	}
	sentinel := errors.New("stop")
	if err := Walk(t.Context(), body(ret), func(p Path) error {
		if len(p.Branches) != 0 || p.Return != ret {
			t.Fatal(p)
		}
		return sentinel
	}); err != sentinel {
		t.Fatal(err)
	}
}

func TestOrderedSteps(t *testing.T) {
	init, write := &ast.AssignStmt{}, &ast.AssignStmt{}
	branch := &ast.IfStmt{Init: init, Cond: ast.NewIdent("ok"), Body: &ast.BlockStmt{List: []ast.Stmt{write}}}
	decl, ret := &ast.DeclStmt{}, &ast.ReturnStmt{}
	got := collect(t, body(decl, branch, ret), 2)
	for i, steps := range [][]ast.Stmt{{decl, init, branch, write}, {decl, init, branch}} {
		if got[i].Return != ret || !slices.Equal(got[i].Steps, steps) || !slices.Equal(got[i].Branches, []Branch{{branch.Cond, i == 0}}) {
			t.Fatalf("path %d: %+v", i, got[i])
		}
	}
	got[1].Steps[0] = ret
	if got[0].Steps[0] != decl {
		t.Fatal("shared steps")
	}
}
