// Package verify combines path proofs and independent replay for one function.
package verify

import (
	"context"
	"errors"
	"go/token"
	"reflect"
	"slices"
	"time"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

type Status string

const (
	Proven   Status = "Proven"
	Violated Status = "Violated"
	Unknown  Status = "Unknown"
	Invalid  Status = "Invalid"
	Error    Status = "Error"
)

type Result struct {
	Function   targets.Function
	Budget     time.Duration
	Version    string // solver version and parameters from the first query
	Parameters []string
	Goals      []Goal  // one per ensures or safe, in source order
	StopReason error   // why proof.Check stopped early, even if all goals were settled
	Errors     []error // all failures, even with no goals or a confirmed violation
	evidence   proof.Evidence
}

// Goal retains every confirmed witness and every inconclusive or failed
// path. A single witness settles the goal even if another path failed.
// Always consult Result.Errors as well when deciding whether a run failed.
type Goal struct {
	targets.Condition
	Status    Status
	Reason    error // first cause or reason for stopping. A timeout matches context.DeadlineExceeded.
	Issues    []PathIssue
	Witnesses []*witness.Witness
}

type PathIssue struct {
	PathIndex int // zero-based, in proof.Check order
	ReturnPos token.Position
	Status    Status // Unknown or Error
	Reason    error
}

// CheckAll verifies ready functions in parallel, returning results in source
// order. Each budget starts after admission. An injected solver may be
// stateful, so it sees serial queries in dependency order.
func CheckAll(ctx context.Context, functions []targets.Function, budget time.Duration, solve proof.Solve) []Result {
	return (*Cache)(nil).CheckAll(ctx, functions, budget, solve)
}

// Check verifies a Ready function. A nil solve selects the local Z3.
// The budget covers the whole check, including replay. A nonpositive
// budget expires immediately. The function and its AST remain read-only.
func Check(ctx context.Context, f targets.Function, budget time.Duration, solve proof.Solve) Result {
	return check(ctx, f, budget, solve, witness.Check)
}

type replayFunc func(context.Context, targets.Function, witness.Candidate, witness.Model) witness.Result

func check(ctx context.Context, f targets.Function, budget time.Duration, solve proof.Solve, replay replayFunc) Result {
	return checkWith(ctx, f, budget, solve, replay, nil)
}

func checkWith(ctx context.Context, f targets.Function, budget time.Duration, solve proof.Solve, replay replayFunc, deps proof.Dependencies) Result {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	r := Result{Function: f, Budget: budget, Goals: make([]Goal, len(f.Goals))}
	for i, condition := range f.Goals {
		r.Goals[i] = Goal{Condition: condition, Status: Unknown}
	}

	// proof.Check streams paths one goal at a time after establishing
	// feasibility and coverage. A stop can interrupt even the last goal.
	goalIndex, closed := 0, 0
	p := deps.Check(ctx, f, solve, func(pair proof.Pair) {
		g := &r.Goals[goalIndex]
		switch pair.Status {
		case proof.Closed:
			closed++
		case proof.Open:
			if pair.Limit != nil {
				g.issue(f, pair, Unknown, pair.Limit)
			} else {
				g.issue(f, pair, Unknown, errors.New(pair.Reason))
			}
		case proof.Candidate:
			v := replay(ctx, f, *pair.Candidate, witness.Exact)
			switch v.Status {
			case witness.Violated:
				// A failed prefix can belong to both continuations of an
				// unexecuted branch. Keep each distinct witness once.
				w := v.Witness
				duplicate := w.Failure != nil && w.Failure.Phase == "body" && slices.ContainsFunc(g.Witnesses, func(old *witness.Witness) bool {
					return old.Failure != nil && *old.Failure == *w.Failure && slices.Equal(old.Path.Branches, w.Path.Branches) && reflect.DeepEqual(old.Inputs, w.Inputs)
				})
				if !duplicate {
					g.Witnesses = append(g.Witnesses, w)
				}
				g.Status, g.Reason = Violated, nil
			case witness.Error:
				r.Errors = append(r.Errors, v.Reason)
				g.issue(f, pair, Error, v.Reason)
			case witness.Unknown:
				g.issue(f, pair, Unknown, v.Reason)
			}
		}
		if pair.PathIndex+1 == pair.PathCount {
			if closed == pair.PathCount {
				g.Status = Proven
			}
			goalIndex++
			closed = 0
		}
	})
	r.Version, r.Parameters, r.evidence = p.Version, p.Parameters, p.Evidence
	if p.Status == proof.Complete {
		return r
	}
	r.StopReason = p.Reason
	if p.Status == proof.Error {
		r.Errors = append(r.Errors, p.Reason)
	}
	for i := range r.Goals {
		g := &r.Goals[i]
		// In a shared session a late process or protocol failure also
		// invalidates unsat answers. Independently replayed witnesses stand.
		if solve == nil && p.Status == proof.Error && g.Status == Proven {
			g.Status, g.Reason = Error, p.Reason
		}
		if g.Status != Unknown {
			continue
		}
		switch p.Status {
		case proof.Invalid:
			g.Status, g.Reason = Invalid, p.Reason
		case proof.Unknown:
			// A deadline also applies to earlier inconclusive goals.
			g.Reason = p.Reason
		case proof.Error:
			if i >= goalIndex {
				g.Status, g.Reason = Error, p.Reason
			}
		}
	}
	return r
}

func (g *Goal) issue(f targets.Function, pair proof.Pair, status Status, reason error) {
	pos := f.Package.FileSet.PositionFor(pair.Path.Return.Pos(), false)
	if pair.Limit != nil {
		pos = pair.Limit.Position
	}
	g.Issues = append(g.Issues, PathIssue{pair.PathIndex, pos, status, reason})
	if g.Status == Unknown && (g.Reason == nil || status == Error) {
		g.Status, g.Reason = status, reason
	}
}
