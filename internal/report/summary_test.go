package report

import (
	"context"
	"errors"
	"go/ast"
	"go/token"
	"reflect"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
	"github.com/iishabakaev/goproof/internal/witness"
)

func checked(name string, statuses ...verify.Status) verify.Result {
	r := verify.Result{Function: targets.Function{Decl: &ast.FuncDecl{Name: ast.NewIdent(name)}, Status: targets.Ready, IntBits: 64}}
	for i, status := range statuses {
		c := targets.Condition{Key: targets.Key{Function: name, Offset: i + 1}}
		r.Function.Goals = append(r.Function.Goals, c)
		r.Goals = append(r.Goals, verify.Goal{Condition: c, Status: status})
	}
	return r
}

func TestExitCode(t *testing.T) {
	p := checked("P", verify.Proven)
	v := checked("V", verify.Violated)
	u := checked("U", verify.Unknown)
	u.StopReason = context.DeadlineExceeded
	bad := checked("Bad", verify.Invalid)
	bad.StopReason = errors.New("infeasible")
	failure := checked("Failure", verify.Error)
	hidden := checked("Hidden", verify.Violated)
	hidden.Errors = []error{errors.New("replay failed")}
	skip := targets.Function{Status: targets.Skipped}
	invalid := targets.Function{Status: targets.Invalid}
	unsupported := targets.Function{Status: targets.Unknown, Goals: p.Function.Goals}
	for _, tc := range []struct {
		name       string
		collected  []targets.Function
		results    []verify.Result
		status     Status
		code       int
		incomplete bool
	}{
		{"empty", nil, nil, NoTargets, 2, false},
		{"only skipped", []targets.Function{skip}, nil, NoTargets, 2, false},
		{"all proven", nil, []verify.Result{p}, Proven, 0, false},
		{"with skipped", []targets.Function{skip}, []verify.Result{p}, Proven, 0, false},
		{"unsupported", []targets.Function{unsupported}, []verify.Result{p}, Unknown, 2, false},
		{"timeout", nil, []verify.Result{p, u}, Unknown, 2, true},
		{"violation", nil, []verify.Result{v}, Violated, 1, false},
		{"timeout and violation", nil, []verify.Result{u, v}, Violated, 1, true},
		{"violation and timeout", nil, []verify.Result{v, u}, Violated, 1, true},
		{"invalid contract", []targets.Function{invalid}, []verify.Result{v}, Invalid, 3, false},
		{"invalid assumptions", nil, []verify.Result{v, bad}, Invalid, 3, false},
		{"error and violation", nil, []verify.Result{failure, v}, Error, 3, true},
		{"violation and error", nil, []verify.Result{v, failure}, Error, 3, true},
		{"error on another path", nil, []verify.Result{hidden}, Error, 3, true},
		{"all priorities", []targets.Function{invalid, skip}, []verify.Result{v, p, u, hidden}, Error, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := targets.Report{Functions: tc.collected}
			for _, r := range tc.results {
				in.Functions = append(in.Functions, r.Function)
			}
			s := Summarize(in, tc.results)
			if s.Status != tc.status || s.ExitCode() != tc.code || s.Incomplete != tc.incomplete || len(s.Functions) != len(in.Functions) {
				t.Fatalf("got %+v, code %d", s, s.ExitCode())
			}
			for i, f := range tc.collected {
				if s.Functions[i].Status != Status(f.Status) || len(s.Functions[i].Open) != len(f.Goals) {
					t.Fatal(s.Functions[i])
				}
			}
			for i, r := range tc.results {
				if !reflect.DeepEqual(s.Functions[len(tc.collected)+i].Result, r) {
					t.Fatalf("lost result for %s", r.Function.Decl.Name)
				}
			}
		})
	}
}

func TestMixedGoals(t *testing.T) {
	for _, tc := range []struct {
		closed verify.Status
		want   Status
		code   int
	}{{verify.Proven, Unknown, 2}, {verify.Violated, Violated, 1}, {verify.Error, Error, 3}} {
		t.Run(string(tc.closed), func(t *testing.T) {
			r := checked("F", verify.Unknown, tc.closed, verify.Proven, verify.Unknown)
			r.Goals[0].Reason = errors.New("undecided")
			s := Summarize(targets.Report{Functions: []targets.Function{r.Function}}, []verify.Result{r})
			f := s.Functions[0]
			if f.Status != tc.want || s.ExitCode() != tc.code || !reflect.DeepEqual(f.Open, []verify.Goal{r.Goals[0], r.Goals[3]}) {
				t.Fatal(s)
			}
		})
	}
}

func TestInterruptedAfterLastGoal(t *testing.T) {
	for _, tc := range []struct {
		goal verify.Status
		want Status
		code int
	}{{verify.Proven, Unknown, 2}, {verify.Violated, Violated, 1}} {
		t.Run(string(tc.goal), func(t *testing.T) {
			r := checked("F", tc.goal)
			r.StopReason = context.Canceled
			s := Summarize(targets.Report{Functions: []targets.Function{r.Function}}, []verify.Result{r})
			f := s.Functions[0]
			if f.Status != tc.want || s.ExitCode() != tc.code || !s.Incomplete || f.StopReason != context.Canceled || f.Goals[0].Status != tc.goal || len(f.Open) != 0 {
				t.Fatal(s)
			}
		})
	}
}

func TestLoadAndFileErrors(t *testing.T) {
	errs := []error{errors.New("load failed")}
	pos := token.Position{Filename: "f.go", Line: 8, Column: 1}
	ds := []targets.Diagnostic{{Position: pos, Message: "invalid directive"}}
	for _, tc := range []struct {
		name   string
		load   loader.Result
		file   []targets.Diagnostic
		status Status
	}{
		{"driver", loader.Result{Errors: errs}, nil, Error},
		{"package", loader.Result{Packages: []loader.Package{{Path: "bad", Errors: errs}}}, nil, Error},
		{"file", loader.Result{}, ds, Invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := targets.Collect(tc.load)
			input.FileInvalid = tc.file
			s := Summarize(input, nil)
			if s.Status != tc.status || s.ExitCode() != 3 || s.Incomplete != (tc.status == Error) {
				t.Fatal(s)
			}

			p := checked("P", verify.Proven)
			v := checked("V", verify.Violated)
			v.Version, v.Parameters, v.Budget = "solver", []string{"-in"}, time.Second
			v.Goals[0].Witnesses = []*witness.Witness{{ConditionPos: pos, ReturnPos: token.Position{Filename: "f.go", Line: 14, Column: 3}}}
			v.Goals[0].Issues = []verify.PathIssue{{Status: verify.Unknown, Reason: context.DeadlineExceeded}}
			input.Build = loader.Build{GOARCH: "amd64", Patterns: []string{"./..."}}
			input.Functions = []targets.Function{p.Function, v.Function, {Status: targets.Unknown, Diagnostics: ds}}
			s = Summarize(input, []verify.Result{v, p})
			if s.Status != tc.status || s.ExitCode() != 3 || s.Incomplete != (tc.status == Error) ||
				!reflect.DeepEqual(s.Load, input.Result) || !reflect.DeepEqual(s.FileInvalid, tc.file) ||
				!reflect.DeepEqual(s.Functions[0].Result, p) || !reflect.DeepEqual(s.Functions[1].Result, v) ||
				!reflect.DeepEqual(s.Functions[2].Function.Diagnostics, ds) {
				t.Fatal(s)
			}
		})
	}
}

func TestAllocateTimeout(t *testing.T) {
	input := targets.Collect(loader.Load(t.Context(), loader.Config{}, "../../examples/allocate"))
	if input.Incomplete() || len(input.Functions) != 1 || input.Functions[0].Status != targets.Ready {
		t.Fatal(input)
	}
	r := verify.Check(t.Context(), input.Functions[0], 0, nil)
	s := Summarize(input, []verify.Result{r})
	f := s.Functions[0]
	if s.ExitCode() != 2 || !s.Incomplete || f.Status != Unknown || len(f.Open) != 4 || len(f.Function.Requires) != 3 {
		t.Fatal(s)
	}
	for i, g := range f.Open {
		if !errors.Is(g.Reason, context.DeadlineExceeded) || g.Position.Line != 8+i || g.Position.Column != 1 {
			t.Fatal(g)
		}
	}
}

func TestIncompleteResults(t *testing.T) {
	p := checked("P", verify.Proven, verify.Proven)
	other := checked("Other", verify.Proven)
	empty := checked("Empty")
	short := p
	short.Goals = short.Goals[:1]
	repeated := p
	repeated.Goals = []verify.Goal{p.Goals[0], p.Goals[0]}
	wrongBuild := p
	wrongBuild.Function.IntBits = 32
	broken := checked("Broken", "")
	for _, tc := range []struct {
		name    string
		source  targets.Function
		results []verify.Result
	}{
		{"no goals", empty.Function, []verify.Result{empty}},
		{"missing function", p.Function, nil},
		{"missing goal", p.Function, []verify.Result{short}},
		{"duplicate goal", p.Function, []verify.Result{repeated}},
		{"duplicate result", p.Function, []verify.Result{p, p}},
		{"unexpected result", p.Function, []verify.Result{p, other}},
		{"another build", p.Function, []verify.Result{wrongBuild}},
		{"unset status", broken.Function, []verify.Result{broken}},
		{"unset target status", targets.Function{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := targets.Report{Functions: []targets.Function{tc.source, other.Function}}
			s := Summarize(in, append([]verify.Result{other}, tc.results...))
			if s.Status != Error || !s.Incomplete || s.ExitCode() != 3 || s.Functions[1].Status != Proven || len(s.Errors)+len(s.Functions[0].Errors) == 0 {
				t.Fatal(s)
			}
		})
	}
}

func TestSolverMetadata(t *testing.T) {
	in := collect(t, map[string]string{"f.go": `package p
//proof:ensures !r
//proof:ensures r
func F() (r bool) { return true }
//proof:ensures r
func G() (r bool) { return true }`})
	calls := 0
	solve := func(_ context.Context, q proof.Query) (solver.Result, error) {
		calls++
		a := solver.Result{Status: solver.Unsat, Version: "first"}
		if calls >= 4 {
			a.Version = "second"
		}
		if q.Kind == proof.Preconditions {
			a.Status = solver.Sat
		} else if calls == 3 {
			a.Status = solver.Sat
			a.Values = map[string]solver.Value{"out": {Bool: true}}
		}
		return a, nil
	}
	var results []verify.Result
	for _, f := range in.Functions {
		results = append(results, verify.Check(t.Context(), f, time.Second, solve))
	}
	s := Summarize(in, results)
	if calls != 7 || s.Status != Error || !s.Incomplete || s.ExitCode() != 3 ||
		s.Functions[0].Status != Error || len(s.Functions[0].Result.Goals[0].Witnesses) != 1 ||
		s.Functions[1].Status != Proven || s.Functions[1].Result.Version != "second" {
		t.Fatalf("calls %d, summary %+v", calls, s)
	}
}
