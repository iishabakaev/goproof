// Package proof checks the prerequisites for proof and searches for a
// violation of each postcondition on each return path of a Ready function.
package proof

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"slices"
	"strings"

	"github.com/iishabakaev/goproof/internal/directive"
	"github.com/iishabakaev/goproof/internal/formula"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

type Kind string

const (
	Defined          Kind = "defined preconditions"
	Safety           Kind = "body safety"
	LocalLimit       Kind = "local slice obligation"
	Preconditions    Kind = "preconditions"
	CallPrecondition Kind = "call precondition"
	Coverage         Kind = "coverage"
	Violation        Kind = "violation"
)

// Query identifies the obligation independently of its SMT-LIB encoding.
// Defined and Safety do not bind outputs. Violation always has a return.
type Query struct {
	Kind      Kind
	Goal      targets.Key
	PathIndex int // zero-based, in paths.Walk order
	Formula   string
	Variables []solver.Variable // read-only, input snapshot, optional results and read observations
}

// Solve must observe the supplied context and use solver.Query's response
// format. The same solver and settings are used throughout a check.
// Test doubles may consistently omit version and parameters.
type Solve func(context.Context, Query) (solver.Result, error)

type Status string

const (
	Complete Status = "Complete" // all pairs reported, possibly open or with candidates
	Invalid  Status = "Invalid"
	Unknown  Status = "Unknown"
	Error    Status = "Error"
)

type Result struct {
	Status     Status
	Reason     error  // why checking stopped before completion
	Version    string // solver metadata from the first query
	observed   bool
	Parameters []string
	Evidence   Evidence // empty unless every pair closed and shutdown succeeded
}

type PairStatus string

const (
	Closed    PairStatus = "Closed"
	Open      PairStatus = "Open"
	Candidate PairStatus = "Candidate"
)

// Pair describes one path of one goal. Only Closed rules out a violation
// on that path. PathIndex ranges from zero to PathCount-1 for each goal.
type Pair struct {
	Goal                 targets.Key
	Path                 paths.Path
	PathIndex, PathCount int
	Status               PairStatus
	Reason               string             // only for Open
	Limit                *subset.Unknown    // position of an open local obligation
	Candidate            *witness.Candidate // only for Candidate, still needs replay
}

// Check uses the caller's context throughout. A nil solve runs one local
// Z3 session per function. Custom solvers receive standalone QF_BV queries.
// After satisfiable preconditions and complete coverage, visit receives each
// pair synchronously in goal order, then paths.Walk order within each goal.
// The caller must supply visit and may retain pairs across errors and timeouts.
// Paths share the original AST and branch slices and must not be modified.
func Check(ctx context.Context, f targets.Function, solve Solve, visit func(Pair)) Result {
	return check(ctx, f, solve, visit, paths.Walk)
}

type walkFunc func(context.Context, targets.Function, func(paths.Path) error) error

func check(ctx context.Context, f targets.Function, solve Solve, visit func(Pair), walk walkFunc) Result {
	return Dependencies(nil).check(ctx, f, solve, visit, walk)
}

// Evidence is issued only here. Reusable proofs keep a self-contained key
// instead of retaining a syntax tree in the analyzer cache.
type Evidence struct {
	key    string
	source *targets.Function
}

func (e Evidence) matches(g *targets.Function) bool {
	if e.key != "" {
		return e.key == g.ProofKey()
	}
	f := e.source
	return f != nil && f.Decl == g.Decl && f.Package == g.Package && f.IntBits == g.IntBits &&
		f.Signature == g.Signature && slices.Equal(f.Requires, g.Requires) && slices.Equal(f.Goals, g.Goals)
}

// Dependencies supplies completed proofs from the current batch or the
// reason a dependency is unavailable. A standalone check has no proofs.
type Dependencies func(*targets.Function) (Evidence, string)

func (d Dependencies) Check(ctx context.Context, f targets.Function, solve Solve, visit func(Pair)) Result {
	return d.check(ctx, f, solve, visit, paths.Walk)
}

func (d Dependencies) check(ctx context.Context, f targets.Function, solve Solve, visit func(Pair), walk walkFunc) Result {
	var result Result
	seen := make(map[*targets.Function]bool)
	for _, x := range f.Calls() {
		if err := ctx.Err(); err != nil {
			return result.stop(err)
		}
		reason := "missing proof of dependency"
		if g := f.Callee(x); g != nil && g.Status == targets.Ready && d != nil {
			if seen[g] {
				continue
			}
			seen[g] = true
			var ev Evidence
			ev, reason = d(g)
			if reason == "" && !ev.matches(g) {
				reason = "dependency not proven"
			}
		}
		if reason != "" {
			return result.stop(f.CallError(x, reason))
		}
	}
	if len(f.Goals) == 0 {
		return result.stop(errors.New("proof: no goals"))
	}
	encode := formula.NewLinear
	if solve != nil {
		encode = formula.New
	}
	e, err := encode(ctx, f)
	if err != nil {
		return result.stop(err)
	}
	closed := true
	emit := func(p Pair) {
		closed = closed && p.Status == Closed
		visit(p)
	}
	base := e.Header
	if solve != nil {
		result = checkQueries(ctx, f, e, base, solve, emit, walk)
	} else {
		// Only input bounds are shared. Requires must be checked for
		// definedness before their truth can be asserted.
		err = solver.WithSession(ctx, base, func(s *solver.Session) {
			result = checkQueries(ctx, f, e, "", func(_ context.Context, q Query) (solver.Result, error) {
				return s.Query(q.Formula, q.Variables)
			}, emit, walk)
		})
	}
	if cause := ctx.Err(); cause != nil {
		if errors.Is(result.Reason, cause) {
			return result
		}
		return result.stop(cause)
	}
	if err != nil && result.Status != Error {
		stage := "solver shutdown"
		if result.Status == "" {
			stage = "preconditions"
		}
		return result.stop(fmt.Errorf("%s: z3: %w", stage, err))
	}
	if result.Status == Complete && closed {
		if key := f.ProofKey(); key != "" {
			result.Evidence.key = key
		} else {
			result.Evidence.source = &f
		}
	}
	return result
}

func checkQueries(ctx context.Context, f targets.Function, e *formula.Encoder, base string, solve Solve, visit func(Pair), walk walkFunc) Result {
	var result Result
	domain, err := formula.Constraints(ctx, e.Requires)
	if err != nil {
		return result.stop(err)
	}
	if e.Undefined != "" {
		m := layout(e, Defined, e.Requires)
		a, err := m.query(ctx, &result, solve, Query{Kind: Defined, Formula: base + domain + "(assert " + e.Undefined + ")\n"})
		if err != nil {
			return result.stop(err)
		}
		switch a.Status {
		case solver.Unknown:
			result.Status, result.Reason = Unknown, fmt.Errorf("defined preconditions: %s", a.Reason)
			return result
		case solver.Sat:
			c, err := m.candidate(ctx, Pair{}, a.Values)
			if err != nil {
				return result.stop(err)
			}
			failure, err := witness.CheckRequires(ctx, f, *c)
			if err != nil {
				return result.stop(err)
			}
			result.Status, result.Reason = Invalid, failure
			return result
		}
	}
	assume := "(assert " + e.P + ")\n"
	// Only the existence check needs an input whose slices can fit. Keep
	// the full length domain for coverage, calls, safety and postconditions.
	inputs := base + domain + assume
	bounds := e.WitnessBounds(nil)
	a, err := result.query(ctx, solve, Query{Kind: Preconditions, Formula: inputs + bounds})
	if err != nil {
		return result.stop(err)
	}
	if a.Status == solver.Unsat && bounds != "" {
		// Only a contradiction independent of storage makes P invalid.
		a, err = result.query(ctx, solve, Query{Kind: Preconditions, Formula: inputs})
		if err != nil {
			return result.stop(err)
		}
		if a.Status == solver.Sat {
			return result.stop(fmt.Errorf("no feasible input for preconditions: %w", witness.ErrSliceSize))
		}
	}
	switch a.Status {
	case solver.Unsat:
		result.Status, result.Reason = Invalid, errors.New("unsatisfiable preconditions")
		return result
	case solver.Unknown:
		result.Status, result.Reason = Unknown, fmt.Errorf("preconditions: %s", a.Reason)
		return result
	}

	e.CheckCall = func(x *ast.CallExpr, r targets.Condition, predicate string, t formula.Trace) error {
		reads, err := formula.Constraints(ctx, e.Requires, t)
		if err != nil {
			return err
		}
		a, err := result.query(ctx, solve, Query{Kind: CallPrecondition, Formula: base + reads + assume + "(assert " + predicate + ")\n"})
		if err == nil && a.Status == solver.Unsat {
			return nil
		}
		reason := fmt.Sprintf("requires %s at %s", r.Directive.Expr, r.Position)
		if err != nil {
			call := f.CallError(x, reason+": "+err.Error())
			call.Cause = err
			return call
		}
		reason += " not proven"
		if a.Status == solver.Unknown {
			reason += ": solver unknown: " + a.Reason
		}
		return f.CallError(x, reason)
	}
	exits, covered, err := encodePaths(ctx, f, e, walk)
	if err != nil {
		return result.stop(err)
	}
	// A panic before a branch belongs to its reached prefix. Include
	// those prefixes alongside normal exits, consistently across paths.
	traces := []formula.Trace{e.Requires}
	for _, x := range exits {
		traces = append(traces, x.Trace)
	}
	reads, err := formula.Constraints(ctx, traces...)
	if err != nil {
		return result.stop(err)
	}
	coverage := base + reads + assume + "(assert (not " + covered + "))\n"
	a, err = result.query(ctx, solve, Query{Kind: Coverage, Formula: coverage})
	if err != nil {
		return result.stop(err)
	}
	switch a.Status {
	case solver.Sat:
		return result.stop(errors.New("proof: return paths do not cover preconditions"))
	case solver.Unknown:
		result.Status, result.Reason = Unknown, fmt.Errorf("coverage: %s", a.Reason)
		return result
	}

	// Body safety is common to all goals. Do not bind a future result
	// or require the rest of the path in order to witness a panic.
	for i := range exits {
		x := &exits[i]
		if x.Failure == "" && len(x.Limits) == 0 {
			continue
		}
		reads, err := formula.Constraints(ctx, e.Requires, x.Trace)
		if err != nil {
			return result.stop(err)
		}
		prefix := base + reads + assume
		if x.Failure != "" {
			m := layout(e, Safety, e.Requires, x.Trace)
			a, err := m.query(ctx, &result, solve, Query{Kind: Safety, PathIndex: i, Formula: prefix + "(assert " + x.Failure + ")\n"})
			if err != nil {
				return result.stop(err)
			}
			switch a.Status {
			case solver.Unknown:
				x.open = a.Reason
				if x.open == "" {
					x.open = "unknown body safety"
				}
				continue
			case solver.Sat:
				x.fault, err = m.candidate(ctx, Pair{Path: x.path}, a.Values)
				if err != nil {
					return result.stop(err)
				}
				continue
			}
		}
		// Excluded prefixes have no fabricated panic witness. Close each
		// on the original input domain before using any continuation.
		for _, limit := range x.Limits {
			a, err := result.query(ctx, solve, Query{Kind: LocalLimit, PathIndex: i, Formula: prefix + "(assert " + limit.Open.Name + ")\n"})
			if err != nil {
				return result.stop(err)
			}
			if a.Status != solver.Unsat {
				x.open = limit.Reason
				if a.Status == solver.Unknown {
					x.open += ": solver unknown: " + a.Reason
				}
				x.limit = &subset.Unknown{Position: f.Package.FileSet.PositionFor(limit.Pos, false), Reason: x.open}
				break
			}
		}
	}
	for j, goal := range f.Goals {
		q, post, err := e.Postcondition(ctx, j)
		if err != nil {
			return result.stop(err)
		}
		for i, x := range exits {
			pair := Pair{Goal: goal.Key, Path: x.path, PathIndex: i, PathCount: len(exits)}
			switch {
			case x.fault != nil:
				c := *x.fault
				c.Goal = goal.Key
				pair.Status, pair.Candidate = Candidate, &c
			case x.open != "":
				pair.Status, pair.Reason, pair.Limit = Open, x.open, x.limit
			case goal.Directive.Kind == directive.Safe:
				// Coverage and body safety discharge safe without an output claim.
				pair.Status = Closed
			default:
				// The target may read the original inputs and this path's real
				// outputs. Other goals and paths contribute no assumptions.
				body, err := formula.Constraints(ctx, e.Requires, x.Trace.After(assume), post.After(x.Bind))
				if err != nil {
					return result.stop(err)
				}
				script := base + body + "(assert " + x.Guard + ")\n(assert (not " + q + "))\n"
				m := layout(e, Violation, e.Requires, x.Trace, post)
				a, err := m.query(ctx, &result, solve, Query{Kind: Violation, Goal: goal.Key, PathIndex: i, Formula: script})
				if err != nil {
					return result.stop(err)
				}
				switch a.Status {
				case solver.Unsat:
					pair.Status = Closed
				case solver.Unknown:
					pair.Status, pair.Reason = Open, a.Reason
				case solver.Sat:
					pair.Status = Candidate
					pair.Candidate, err = m.candidate(ctx, pair, a.Values)
					if err != nil {
						return result.stop(err)
					}
				}
			}
			visit(pair)
			if err := ctx.Err(); err != nil {
				return result.stop(err)
			}
		}
	}
	result.Status = Complete
	return result
}

func (r *Result) query(ctx context.Context, solve Solve, q Query) (solver.Result, error) {
	if err := ctx.Err(); err != nil {
		return solver.Result{}, err
	}
	a, err := solve(ctx, q)
	if !r.observed {
		r.observed = true
		r.Version, r.Parameters = a.Version, slices.Clone(a.Parameters)
	}
	if cause := ctx.Err(); cause != nil {
		return a, cause
	}
	if err != nil {
		return a, fmt.Errorf("%s: %w", q.Kind, err)
	}
	switch a.Status {
	case solver.Sat, solver.Unsat, solver.Unknown:
		if a.Version != r.Version || !slices.Equal(a.Parameters, r.Parameters) {
			return a, fmt.Errorf("%s: expected version %q parameters %q, got version %q parameters %q",
				q.Kind, r.Version, r.Parameters, a.Version, a.Parameters)
		}
		return a, nil
	default:
		return a, fmt.Errorf("%s: unexpected solver status %q", q.Kind, a.Status)
	}
}

const pathLimit = 128

// PathLimitError counts syntactic paths, including unreachable ones.
type PathLimitError struct {
	Limit, Attempted int
}

func (e *PathLimitError) Error() string {
	return fmt.Sprintf("path limit %d, attempted %d", e.Limit, e.Attempted)
}

func (r Result) stop(err error) Result {
	r.Status, r.Reason = Error, err
	var limit *PathLimitError
	var readLimit *formula.ReadLimitError
	var call *targets.CallError
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, witness.ErrSliceSize) || errors.As(err, &limit) || errors.As(err, &readLimit) || errors.As(err, &call) && call.Cause == nil {
		r.Status = Unknown
	}
	return r
}

type exit struct {
	path paths.Path
	formula.Execution
	fault *witness.Candidate
	open  string
	limit *subset.Unknown
}

func encodePaths(ctx context.Context, f targets.Function, e *formula.Encoder, walk walkFunc) ([]exit, string, error) {
	var exits []exit
	var guards []string
	err := walk(ctx, f, func(p paths.Path) error {
		if len(exits) >= pathLimit {
			if err := ctx.Err(); err != nil {
				return err
			}
			return &PathLimitError{Limit: pathLimit, Attempted: len(exits) + 1}
		}
		x, err := e.Execute(ctx, p)
		if err != nil {
			return err
		}
		exits = append(exits, exit{path: p, Execution: x})
		guards = append(guards, x.Guard)
		if x.Failure != "" {
			guards = append(guards, x.Failure)
		}
		for _, limit := range x.Limits {
			guards = append(guards, limit.Open.Name)
		}
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if len(exits) == 0 {
		return nil, "", errors.New("proof: no return paths")
	}
	return exits, combine("or", guards), nil
}

// combine joins a nonempty list without relying on unary and/or.
func combine(op string, terms []string) string {
	if len(terms) == 1 {
		return terms[0]
	}
	return "(" + op + " " + strings.Join(terms, " ") + ")"
}
