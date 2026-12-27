// Package verify combines path proofs and independent replay for one function.
package verify

import (
	"context"
	"errors"
	"go/token"
	"runtime"
	"sync"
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
	Goals      []Goal  // one per ensures, in source order
	StopReason error   // why proof.Check stopped early, even if all goals were settled
	Errors     []error // all failures, even with no goals or a confirmed violation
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

// Analysis drivers may also run packages in parallel. Bound local Z3
// processes across passes, including on hosts with many logical CPUs.
var slots = make(chan struct{}, min(8, runtime.GOMAXPROCS(0)))

// CheckAll verifies ready functions in parallel, returning results in source
// order. Each budget starts after admission. An injected solver may be
// stateful, so it sees the same serial query order as individual Check calls.
func CheckAll(ctx context.Context, functions []targets.Function, budget time.Duration, solve proof.Solve) []Result {
	return (*Cache)(nil).CheckAll(ctx, functions, budget, solve)
}

// CheckAll also reuses completed local proofs from earlier passes of this
// analyzer. Self-contained functions with identical proof keys can share
// a successful check within one batch even with a nil cache. Dependencies
// outside the function, and other outcomes, require separate checks.
func (c *Cache) CheckAll(ctx context.Context, functions []targets.Function, budget time.Duration, solve proof.Solve) []Result {
	var results []Result
	for _, f := range functions {
		if f.Status == targets.Ready {
			results = append(results, Result{Function: f})
		}
	}
	if solve != nil || budget <= 0 || len(results) == 0 {
		for i := range results {
			results[i] = Check(ctx, results[i].Function, budget, solve)
		}
		return results
	}
	cache := c.current(ctx, budget)
	var wg sync.WaitGroup
	run := func(i int, key string) {
		f := results[i].Function
		select {
		case slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-slots }()
				results[i] = Check(ctx, f, budget, nil)
				cache.remember(key, results[i])
			})
		case <-ctx.Done():
			results[i] = Check(ctx, f, budget, nil)
		}
	}
	first := make(map[string]int)
	type duplicate struct{ index, original int }
	var duplicates []duplicate
	for i := range results {
		f := results[i].Function
		key := f.ProofKey()
		if key != "" && ctx.Err() == nil {
			if p, ok := cache.lookup(key); ok {
				results[i] = p.result(f, budget)
				continue
			}
			if j, ok := first[key]; ok {
				duplicates = append(duplicates, duplicate{i, j})
				continue
			}
			first[key] = i
		}
		run(i, key)
	}
	wg.Wait()
	for _, d := range duplicates {
		f := results[d.index].Function
		r := results[d.original]
		if ctx.Err() == nil && r.fullyProven() {
			results[d.index] = cachedProof{r.Version, r.Parameters}.result(f, budget)
		} else {
			run(d.index, "")
		}
	}
	wg.Wait()
	return results
}

// Check verifies a Ready function. A nil solve selects the local Z3.
// The budget covers the whole check, including replay. A nonpositive
// budget expires immediately. The function and its AST remain read-only.
func Check(ctx context.Context, f targets.Function, budget time.Duration, solve proof.Solve) Result {
	return check(ctx, f, budget, solve, witness.Check)
}

type replayFunc func(context.Context, targets.Function, witness.Candidate, witness.Model) witness.Result

func check(ctx context.Context, f targets.Function, budget time.Duration, solve proof.Solve, replay replayFunc) Result {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	r := Result{Function: f, Budget: budget, Goals: make([]Goal, len(f.Goals))}
	for i, condition := range f.Goals {
		r.Goals[i] = Goal{Condition: condition, Status: Unknown}
	}

	// proof.Check streams paths one goal at a time after establishing
	// feasibility and coverage. A stop can interrupt even the last goal.
	goalIndex, closed := 0, 0
	p := proof.Check(ctx, f, solve, func(pair proof.Pair) {
		g := &r.Goals[goalIndex]
		switch pair.Status {
		case proof.Closed:
			closed++
		case proof.Open:
			g.issue(f, pair, Unknown, errors.New(pair.Reason))
		case proof.Candidate:
			v := replay(ctx, f, *pair.Candidate, witness.Exact)
			switch v.Status {
			case witness.Violated:
				g.Witnesses = append(g.Witnesses, v.Witness)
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
	r.Version, r.Parameters = p.Version, p.Parameters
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
	g.Issues = append(g.Issues, PathIssue{pair.PathIndex, pos, status, reason})
	if g.Status == Unknown && (g.Reason == nil || status == Error) {
		g.Status, g.Reason = status, reason
	}
}
