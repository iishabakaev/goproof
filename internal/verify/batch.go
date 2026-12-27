package verify

import (
	"context"
	"go/ast"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

// Analysis drivers may also run packages in parallel. Bound local Z3
// processes across passes, including on hosts with many logical CPUs.
var slots = make(chan struct{}, min(8, runtime.GOMAXPROCS(0)))

// CheckAll schedules a level only after all of its dependencies have
// finished, including solver shutdown. Waiting consumes no solver slot.
// Results stay in source order. Only self-contained proofs are reusable.
func (c *Cache) CheckAll(ctx context.Context, functions []targets.Function, budget time.Duration, solve proof.Solve) []Result {
	var results []Result
	index := make(map[*ast.FuncDecl]int)
	for _, f := range functions {
		if f.Status == targets.Ready {
			i := len(results)
			if _, found := index[f.Decl]; found {
				i = -1 // ambiguous dependency
			}
			index[f.Decl] = i
			results = append(results, Result{Function: f})
		}
	}
	pending := make([]int, len(results))
	users := make([][]int, len(results))
	var ready []int
	for i, r := range results {
		for _, x := range r.Function.Calls() {
			g := r.Function.Callee(x)
			if g == nil {
				continue // the proof gate rejects unresolved edges
			}
			if j, ok := index[g.Decl]; ok && j >= 0 {
				pending[i]++
				users[j] = append(users[j], i)
			}
		}
		if pending[i] == 0 {
			ready = append(ready, i)
		}
	}
	// Missing declarations are rejected here, never supplied from outside
	// the batch. Compare the collected contract too, before trusting a result.
	deps := func(g *targets.Function) (proof.Evidence, string) {
		j, ok := index[g.Decl]
		if !ok || j < 0 {
			return proof.Evidence{}, "missing or ambiguous dependency"
		}
		if pending[j] != 0 {
			return proof.Evidence{}, "cyclic call dependency"
		}
		r := results[j]
		f := r.Function
		if f.Package != g.Package || f.IntBits != g.IntBits || f.Signature != g.Signature ||
			!slices.Equal(f.Inputs, g.Inputs) || !slices.Equal(f.Outputs, g.Outputs) ||
			!slices.Equal(f.Requires, g.Requires) || !slices.Equal(f.Goals, g.Goals) || !r.allProven() {
			return proof.Evidence{}, "dependency not proven"
		}
		return r.evidence, ""
	}

	var cache *proofs
	if solve == nil && budget > 0 && len(results) != 0 {
		cache = c.current(ctx, budget)
	}
	for len(ready) > 0 {
		cache.checkLevel(ctx, results, ready, budget, solve, deps)
		var next []int
		for _, i := range ready {
			for _, j := range users[i] {
				pending[j]--
				if pending[j] == 0 {
					next = append(next, j)
				}
			}
		}
		ready = next
	}
	// What remains is a cycle or depends on one. The gate above rejects
	// the first unresolved edge even in a syntactically dead branch.
	for i, n := range pending {
		if n != 0 {
			results[i] = checkWith(ctx, results[i].Function, budget, solve, witness.Check, deps)
		}
	}
	return results
}

func (cache *proofs) checkLevel(ctx context.Context, results []Result, level []int, budget time.Duration, solve proof.Solve, deps proof.Dependencies) {
	var wg sync.WaitGroup
	run := func(i int, key string) {
		f := results[i].Function
		if solve != nil || budget <= 0 {
			results[i] = checkWith(ctx, f, budget, solve, witness.Check, deps)
			return
		}
		select {
		case slots <- struct{}{}:
			wg.Go(func() {
				defer func() { <-slots }()
				results[i] = checkWith(ctx, f, budget, nil, witness.Check, deps)
				cache.remember(key, results[i])
			})
		case <-ctx.Done():
			results[i] = Check(ctx, f, budget, nil)
		}
	}
	first := make(map[string]int)
	type duplicate struct{ index, original int }
	var duplicates []duplicate
	for _, i := range level {
		f := results[i].Function
		key := ""
		if solve == nil && budget > 0 && ctx.Err() == nil {
			key = f.ProofKey()
		}
		if key != "" {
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
			results[d.index] = cachedProof{r.Version, r.Parameters, r.evidence}.result(f, budget)
		} else {
			run(d.index, "")
		}
	}
	wg.Wait()
}
