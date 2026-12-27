// Package proof checks the prerequisites for proof and searches for a
// violation of each postcondition on each return path of a Ready function.
package proof

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iishabakaev/goproof/internal/formula"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

type Kind string

const (
	Preconditions Kind = "preconditions"
	Coverage      Kind = "coverage"
	Violation     Kind = "violation"
)

// Query identifies the obligation independently of its SMT-LIB encoding.
// Goal, PathIndex and Variables are set only for Violation.
type Query struct {
	Kind      Kind
	Goal      targets.Key
	PathIndex int // zero-based, in paths.Walk order
	Formula   string
	Variables []solver.Variable // read-only, input leaves in declaration order then output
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
	Version    string // solver metadata from the preconditions query
	Parameters []string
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
	var result Result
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
	base := e.Header + "(assert " + e.P + ")\n"
	if solve != nil {
		return checkQueries(ctx, f, e, base, solve, visit, walk)
	}

	// Input bounds and preconditions are common to every obligation. Keep
	// them outside push/pop. Coverage and each path still have their own scope.
	err = solver.WithSession(ctx, base, func(s *solver.Session) {
		result = checkQueries(ctx, f, e, "", func(_ context.Context, q Query) (solver.Result, error) {
			return s.Query(q.Formula, q.Variables)
		}, visit, walk)
	})
	if ctx.Err() != nil {
		return result.stop(ctx.Err())
	}
	if err != nil && result.Status != Error {
		stage := "solver shutdown"
		if result.Status == "" {
			stage = "preconditions"
		}
		return result.stop(fmt.Errorf("%s: z3: %w", stage, err))
	}
	return result
}

func checkQueries(ctx context.Context, f targets.Function, e *formula.Encoder, base string, solve Solve, visit func(Pair), walk walkFunc) Result {
	var result Result
	a, err := result.query(ctx, solve, Query{Kind: Preconditions, Formula: base})
	if err != nil {
		return result.stop(err)
	}
	switch a.Status {
	case solver.Unsat:
		result.Status, result.Reason = Invalid, errors.New("unsatisfiable preconditions")
		return result
	case solver.Unknown:
		result.Status, result.Reason = Unknown, fmt.Errorf("preconditions: %s", a.Reason)
		return result
	}

	exits, covered, err := encodePaths(ctx, f, e, walk)
	if err != nil {
		return result.stop(err)
	}
	// A model of P and not (G_1 or ... or G_n) is a missing execution.
	coverage := base + "(assert (not " + covered + "))\n"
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

	vars := variables(e)
	for j, goal := range f.Goals {
		q, err := e.Goal(ctx, j)
		if err != nil {
			return result.stop(err)
		}
		for i, x := range exits {
			// Bind out to this return only. No other goal is assumed.
			script := base + x.bind + "(assert " + x.guard + ")\n(assert (not " + q + "))\n"
			a, err := result.query(ctx, solve, Query{Kind: Violation, Goal: goal.Key, PathIndex: i, Formula: script, Variables: vars})
			if err != nil {
				return result.stop(err)
			}
			pair := Pair{Goal: goal.Key, Path: x.path, PathIndex: i, PathCount: len(exits)}
			switch a.Status {
			case solver.Unsat:
				pair.Status = Closed
			case solver.Unknown:
				pair.Status, pair.Reason = Open, a.Reason
			case solver.Sat:
				pair.Status = Candidate
				pair.Candidate, err = candidate(ctx, pair, e, a.Values)
				if err != nil {
					return result.stop(err)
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
	if q.Kind == Preconditions {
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
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &limit) {
		r.Status = Unknown
	}
	return r
}

type exit struct {
	path        paths.Path
	guard, bind string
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
		g, err := guard(ctx, e, p)
		if err != nil {
			return err
		}
		bind, err := e.Return(ctx, p.Return.Results[0])
		if err != nil {
			return err
		}
		exits = append(exits, exit{p, g, bind})
		guards = append(guards, g)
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

func guard(ctx context.Context, e *formula.Encoder, p paths.Path) (string, error) {
	if len(p.Branches) == 0 {
		return "true", nil
	}
	terms := make([]string, len(p.Branches))
	for i, b := range p.Branches {
		g, err := e.Branch(ctx, b.Cond, b.Taken)
		if err != nil {
			return "", err
		}
		terms[i] = g
	}
	return combine("and", terms), nil
}

// combine joins a nonempty list without relying on unary and/or.
func combine(op string, terms []string) string {
	if len(terms) == 1 {
		return terms[0]
	}
	return "(" + op + " " + strings.Join(terms, " ") + ")"
}
