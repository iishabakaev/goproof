package verify

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
)

// Cache belongs to one analyzer, never to the workspace on disk. A driver
// must keep its solver installation and environment stable during a pass.
type Cache struct {
	mu     sync.Mutex
	path   string
	info   os.FileInfo
	budget time.Duration
	proofs *proofs
}

// Detect a missing or replaced executable even when Z3 reports the same
// version. A concurrent pass can finish writing only to its own generation.
func (c *Cache) current(ctx context.Context, budget time.Duration) *proofs {
	if c == nil {
		return nil
	}
	// Each extraction has a fresh path, but the bytes are part of the
	// analyzer binary and cannot change between passes.
	if solver.BundledVersion != "" {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.proofs == nil || c.budget != budget {
			c.budget = budget
			c.proofs = &proofs{entries: make(map[string]cachedProof)}
		}
		return c.proofs
	}
	path, err := exec.LookPath(solver.Executable(ctx))
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(path)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.proofs = nil
		return nil
	}
	if c.proofs == nil || c.path != path || c.budget != budget ||
		!os.SameFile(info, c.info) || info.Size() != c.info.Size() ||
		info.Mode() != c.info.Mode() || !info.ModTime().Equal(c.info.ModTime()) {
		c.path, c.info, c.budget = path, info, budget
		c.proofs = &proofs{entries: make(map[string]cachedProof)}
	}
	return c.proofs
}

// Only retain solver metadata and key-based evidence. The next pass
// supplies fresh syntax and positions.
type cachedProof struct {
	version    string
	parameters []string
	evidence   proof.Evidence
}

func (r Result) fullyProven() bool {
	return r.Version != "" && r.allProven()
}

// An injected solver can omit version metadata, but never a goal.
func (r Result) allProven() bool {
	if r.StopReason != nil || len(r.Errors) != 0 || len(r.Goals) == 0 || len(r.Goals) != len(r.Function.Goals) {
		return false
	}
	for i, g := range r.Goals {
		if g.Condition != r.Function.Goals[i] || g.Status != Proven || g.Reason != nil || len(g.Issues) > 0 || len(g.Witnesses) > 0 {
			return false
		}
	}
	return true
}

func (p cachedProof) result(f targets.Function, budget time.Duration) Result {
	r := Result{Function: f, Budget: budget, Version: p.version, Parameters: slices.Clone(p.parameters),
		Goals: make([]Goal, len(f.Goals)), evidence: p.evidence}
	for i, condition := range f.Goals {
		r.Goals[i] = Goal{Condition: condition, Status: Proven}
	}
	return r
}

type proofs struct {
	mu      sync.Mutex
	entries map[string]cachedProof
	order   []string
	next    int
}

// ProofKey also bounds the size of each key.
const proofCapacity = 1024

func (p *proofs) lookup(key string) (cachedProof, bool) {
	if p == nil {
		return cachedProof{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	hit, ok := p.entries[key]
	return hit, ok
}

func (p *proofs) remember(key string, r Result) {
	if p == nil || key == "" || !r.fullyProven() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.entries[key]; ok {
		return
	}
	if len(p.order) == proofCapacity {
		delete(p.entries, p.order[p.next])
		p.order[p.next] = key
		p.next = (p.next + 1) % proofCapacity
	} else {
		p.order = append(p.order, key)
	}
	p.entries[key] = cachedProof{r.Version, slices.Clone(r.Parameters), r.evidence}
}
