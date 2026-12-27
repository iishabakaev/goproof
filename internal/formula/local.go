package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"strconv"

	"github.com/iishabakaev/goproof/internal/subset"
)

// No header can escape or be rebound. Each path owns one version chain
// per declaration. Its base is zero or the last completed full fill.
type localSlice struct {
	ref, length term
	writes      []write
	fill        term // F with the counter as its only unbound variable
}

type write struct{ index, value term }

func (e *Encoder) local(x ast.Expr) *localSlice {
	id, ok := ast.Unparen(x).(*ast.Ident)
	if !ok {
		return nil
	}
	v, _ := e.fn.Package.TypesInfo.Uses[id].(*types.Var)
	return e.locals[v]
}

// Guard the continuation, but retain the excluded prefix for coverage and
// an independent universal query. Neither limit is an input assumption.
func (e *Encoder) require(pos token.Pos, condition, reason string) {
	e.expansion.limits++
	open := e.symbol("limit"+strconv.Itoa(e.expansion.limits), types.Bool)
	e.trace.Limits = append(e.trace.Limits, Limit{Open: open, Pos: pos, Reason: reason,
		predicate: "(and " + e.reach() + " (not " + condition + "))"})
	e.safety = append(e.safety, "(not "+open.Name+")")
}

func (e *Encoder) allocate(ctx context.Context, p subset.Place, call *ast.CallExpr) error {
	v, err := e.expr(ctx, call.Args[1], nil)
	if err != nil {
		return err
	}
	n := e.defs.define(v)
	e.allocations++
	ref := term{e.number(len(e.Inputs) + e.allocations), e.width}
	ge, le := "bvsge", "bvsle"
	if e.linear {
		ge, le = ">=", "<="
	}
	valid := "(" + ge + " " + n.text + " " + e.number(0) + ")"
	if _, err := e.access(call.Pos(), ref, term{}, n, valid, nil, nil); err != nil {
		return err
	}
	e.trace.Reads[len(e.trace.Reads)-1].Local = subset.Allocate
	maxLen := subset.AllocationLimit(e.fn.Package.TypesSizes)
	e.require(call.Pos(), "("+le+" "+n.text+" "+e.number(int(maxLen))+")",
		fmt.Sprintf("make: cannot prove slice length within conservative allocation limit %d", maxLen))
	if p.Root != nil {
		if e.locals == nil {
			e.locals = make(map[*types.Var]*localSlice)
		}
		e.names[p] = ref
		e.locals[p.Root] = &localSlice{ref: ref, length: n}
	}
	return nil
}

func (e *Encoder) observe(s *localSlice, pos token.Pos, op subset.LocalOp, index, value, iteration term) error {
	if _, err := e.access(pos, s.ref, index, s.length, e.inBounds(index, s.length), nil, nil); err != nil {
		return err
	}
	r := &e.trace.Reads[len(e.trace.Reads)-1]
	r.Local = op
	r.Value = e.symbol(r.Source.Name+"value", types.Int)
	if op == subset.Load {
		value.text = "(ite " + r.Valid.Name + " " + value.text + " " + e.number(0) + ")"
	}
	r.value = value
	if iteration.text != "" {
		r.Iteration = e.symbol(r.Source.Name+"step", types.Int)
		r.iteration = iteration
	}
	return nil
}

func (e *Encoder) store(cell *ast.IndexExpr, index, value term) error {
	s := e.local(cell.X)
	if s == nil {
		return fmt.Errorf("unbound local slice store")
	}
	if err := e.observe(s, cell.Lbrack, subset.Store, index, value, term{}); err != nil {
		return err
	}
	s.writes = append(s.writes, write{index, value})
	return nil
}

func (e *Encoder) load(ctx context.Context, s *localSlice, cell *ast.IndexExpr) ([]term, error) {
	i, err := e.expr(ctx, cell.Index, nil)
	if err != nil {
		return nil, err
	}
	i = e.defs.define(i)
	v := e.zero(types.Int)
	if s.fill.text != "" {
		v = atIndex(s.fill, i)
	}
	// All operands already denote the state before their respective
	// stores. Last matching index wins, including simultaneous writes.
	for _, w := range s.writes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v = e.defs.define(term{"(ite (= " + i.text + " " + w.index.text + ") " + w.value.text + " " + v.text + ")", e.width})
	}
	v = e.defs.define(v)
	if err := e.observe(s, cell.Lbrack, subset.Load, i, v, term{}); err != nil {
		return nil, err
	}
	return []term{v}, nil
}

// All other names are entry terms (arg, read or prior let bindings).
// Bind only the fresh counter for each observation, without textual substitution.
func atIndex(body, i term) term {
	return term{"(let ((fillIndex " + i.text + ")) " + body.text + ")", body.bits}
}

// checkFill fixes N, the counter and the sole store. The RHS is total
// machine arithmetic over the counter and the frozen entry environment.
// At i=0 the prefix is empty. For 0<=i<N<=MaxInt, writing at i leaves
// both k<i and k>i unchanged and establishes F(i). Thus at the next head
// A[k] = if k<i then F(k) else A0[k]. The step i+1<=N cannot wrap and
// decreases the natural variant N-i. At i=N the old version is dead.
// A shifted store never installs that summary: +1 first fails at N-1,
// -1 at zero. Record the actual final attempt of each nonempty loop.
func (e *Encoder) fill(ctx context.Context, stmt ast.Stmt) error {
	f, ok := e.fn.Fills[stmt]
	if !ok {
		return fmt.Errorf("missing checked loop")
	}
	s := e.local(f.Target.X)
	if s == nil {
		return fmt.Errorf("unbound loop destination")
	}
	n := s.length
	if f.Bound != nil {
		b, err := e.expr(ctx, f.Bound, nil)
		if err != nil {
			return err
		}
		e.require(f.Bound.Pos(), "(= "+b.text+" "+n.text+")", "cannot prove loop bound equals destination length")
	}
	i := e.zero(types.Int)
	if f.Shift >= 0 {
		op := "bvsub"
		if e.linear {
			op = "-"
		}
		i = e.defs.define(term{"(" + op + " " + n.text + " " + e.number(1) + ")", e.width})
	}
	frame := *e
	frame.names = maps.Clone(e.names)
	counter := subset.Place{Root: e.fn.Package.TypesInfo.Defs[f.Counter].(*types.Var)}
	frame.names[counter] = i
	j, err := frame.expr(ctx, f.Target.Index, nil)
	if err != nil {
		return err
	}
	frame.names[counter] = term{"fillIndex", e.width}
	frame.defs = nil // keep the entire scalar RHS inside the counter binding
	body, err := frame.expr(ctx, f.Value, nil)
	if err != nil {
		return err
	}
	prefix := e.conditions
	e.conditions = append(prefix, "(distinct "+n.text+" "+e.number(0)+")")
	err = e.observe(s, f.Target.Lbrack, subset.LoopStore, e.defs.define(j), e.defs.define(atIndex(body, i)), i)
	e.conditions = prefix
	if err != nil {
		return err
	}
	if f.Shift == 0 {
		s.fill, s.writes = body, nil
	}
	return nil
}
