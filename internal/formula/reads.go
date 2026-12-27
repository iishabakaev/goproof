package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/subset"
)

// Bound the work to encode reads, never the number of cells in a slice.
// String representatives are reserved for this entire budget before encoding.
const (
	maxReads      = 1024
	maxReadLeaves = 8192
	maxEqualities = 1 << 18
)

type ReadLimitError struct{}

func (*ReadLimitError) Error() string { return "read expansion limit exceeded" }

// Read describes one attempted access, including those evaluated in callees.
// Active refers to the prefix before the operation. For slices the index has
// its exact expression width, independently of the widths of earlier indices.
type Read struct {
	Pos                   token.Pos
	Steps, Branches       int
	Active, Valid, Source Symbol
	Index, Length         Symbol // absent for dereferences
	Values                []Symbol
	elem                  types.Type
	active, valid         string
	source, index, length term
	// Local accesses are definitions over the path's own versions, never
	// observations of the immutable input function in Constraints.
	Local            subset.LocalOp
	Value, Iteration Symbol
	value, iteration term
}

// Limit is an open prefix if the solver cannot exclude its predicate.
// Such a prefix neither returns normally nor establishes a panic.
type Limit struct {
	Open      Symbol
	Pos       token.Pos
	Reason    string
	predicate string
}

// A Trace is sealed inside the lets of its own path or contract. Only the
// fresh symbols escape. Traces can then be combined for any one query.
type Trace struct {
	Reads  []Read
	Limits []Limit
	script string
}

// After places declarations or assertions before this trace in a query.
func (t Trace) After(binding string) Trace {
	t.script = binding + t.script
	return t
}

func (r Read) Symbols() []Symbol {
	s := []Symbol{r.Active, r.Valid, r.Source}
	for _, v := range []Symbol{r.Index, r.Length, r.Value, r.Iteration} {
		if v.Name != "" {
			s = append(s, v)
		}
	}
	return append(s, r.Values...)
}

func (e *Encoder) seal() Trace {
	tr := *e.trace
	if len(tr.Reads) == 0 && len(tr.Limits) == 0 {
		return tr
	}
	var b strings.Builder
	var defs []string
	tie := func(s Symbol, v string) {
		if s.Name != "" {
			defs = append(defs, "(= "+s.Name+" "+v+")")
		}
	}
	for _, l := range tr.Limits {
		b.WriteString(l.Open.declaration(e.linear))
		tie(l.Open, l.predicate)
	}
	for _, r := range tr.Reads {
		for _, s := range r.Symbols() {
			b.WriteString(s.declaration(e.linear))
		}
		tie(r.Active, r.active)
		tie(r.Valid, r.valid)
		tie(r.Source, r.source.text)
		tie(r.Index, r.index.text)
		tie(r.Length, r.length.text)
		tie(r.Value, r.value.text)
		tie(r.Iteration, r.iteration.text)
		for _, s := range r.Values {
			b.WriteString(e.domain(s))
		}
	}
	b.WriteString("(assert " + e.defs.wrap(conjunction(defs)) + ")\n")
	tr.script = b.String()
	return tr
}

// Constraints implements a finite observation of an immutable function from
// (source,index) to a record. Any assignment obeying these equalities extends
// to the whole slice by filling unobserved positions with zero. Totalizing
// unused and out-of-bounds observations adds no assumptions about reachability.
func Constraints(ctx context.Context, traces ...Trace) (string, error) {
	var b strings.Builder
	var seen []Read
	work := 0
	for _, tr := range traces {
		b.WriteString(tr.script)
		for _, r := range tr.Reads {
			if len(r.Values) == 0 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			for _, old := range seen {
				if !types.Identical(old.elem, r.elem) {
					continue
				}
				work += len(r.Values)
				if work > maxEqualities {
					return "", &ReadLimitError{}
				}
				width := max(old.Index.Bits, r.Index.Bits)
				a, c := term{old.Index.Name, old.Index.Bits}, term{r.Index.Name, r.Index.Bits}
				eq := make([]string, len(r.Values))
				for j, s := range r.Values {
					eq[j] = "(= " + s.Name + " " + old.Values[j].Name + ")"
				}
				fmt.Fprintf(&b, "(assert (=> (and (= %s %s) (= %s %s)) %s))\n", old.Source.Name, r.Source.Name, a.extend(width), c.extend(width), conjunction(eq))
			}
			seen = append(seen, r)
		}
	}
	return b.String(), ctx.Err()
}

func (e *Encoder) symbol(name string, kind types.BasicKind) Symbol {
	s := Symbol{Name: name, Kind: kind}
	switch kind {
	case types.Int, subset.Reference:
		s.Bits = e.width
	case types.String:
		s.Bits = e.strings.width()
	}
	return s
}

func (e *Encoder) domain(s Symbol) string {
	if s.Kind == types.String {
		return e.stringDomain(s)
	}
	if e.linear && s.Kind == types.Int {
		return fmt.Sprintf("(assert (and (<= (- %s) %s) (< %s %s)))\n", e.half, s.Name, s.Name, e.half)
	}
	return ""
}

func (e *Encoder) number(n int) string {
	if e.linear {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("(_ bv%d %d)", n, e.width)
}

func (e *Encoder) snapshotDomain(b *strings.Builder) {
	for _, s := range e.sources {
		id := e.Inputs[s.Slot].Name
		z := e.number(0)
		fmt.Fprintf(b, "(assert (or (= %s %s) (= %s %s)))\n", id, z, id, e.number(s.Slot+1))
		if s.Slice {
			ge := "bvsge"
			if e.linear {
				ge = ">="
			}
			length := e.Inputs[s.Start].Name
			fmt.Fprintf(b, "(assert (%s %s %s))\n(assert (=> (= %s %s) (= %s %s)))\n", ge, length, z, id, z, length, z)
		}
	}
}

// WitnessBounds limits individual backing arrays when looking for an
// input. A nil length requests all bounds for the existence check. With
// a model, refine only if a length exceeds its limit.
func (e *Encoder) WitnessBounds(length func(string) int64) string {
	var b strings.Builder
	needed := length == nil
	for _, src := range e.sources {
		if !src.Slice {
			continue
		}
		size := e.fn.Package.TypesSizes.Sizeof(src.Elem)
		if size <= 1 {
			continue
		}
		maxBytes := uint64(1)<<e.width - 1
		limit := int64(maxBytes / uint64(size))
		name := e.Inputs[src.Start].Name
		needed = needed || length(name) > limit
		if e.linear {
			fmt.Fprintf(&b, "(assert (<= %s %d))\n", name, limit)
		} else {
			fmt.Fprintf(&b, "(assert (bvsle %s (_ bv%d %d)))\n", name, limit, e.width)
		}
	}
	if !needed {
		return ""
	}
	return b.String()
}

// Lookup handles conditional sources returned by proven helpers as well as
// ordinary copies. The default values are used only for the zero handle.
func (e *Encoder) lookup(ref term, elem types.Type, slice bool, leaves []subset.Leaf) []term {
	values := make([]term, len(leaves))
	var choices []subset.Source
	for _, s := range e.sources {
		if slice == s.Slice && types.Identical(s.Elem, elem) {
			choices = append(choices, s)
		}
	}
	for i, f := range leaves {
		v := e.zero(f.Kind)
		if len(choices) > 0 {
			var b strings.Builder
			for _, s := range choices {
				fmt.Fprintf(&b, "(ite (= %s %s) %s ", ref.text, e.number(s.Slot+1), e.Inputs[s.Start+i].Name)
			}
			b.WriteString(v.text)
			b.WriteString(strings.Repeat(")", len(choices)))
			v.text = b.String()
		}
		values[i] = v
	}
	return values
}

func (e *Encoder) length(ref term, t types.Type) term {
	elem := t.Underlying().(*types.Slice).Elem()
	return e.lookup(ref, elem, true, []subset.Leaf{{Kind: types.Int}})[0]
}

func (e *Encoder) reach() string {
	return conjunction(slices.Concat(e.conditions, e.safety))
}

func (e *Encoder) access(pos token.Pos, src, idx, n term, ok string, elem types.Type, leaves []subset.Leaf) ([]term, error) {
	e.expansion.reads++
	e.expansion.leaves += len(leaves)
	if e.expansion.reads > maxReads || e.expansion.leaves > maxReadLeaves {
		return nil, &ReadLimitError{}
	}
	name := "read" + strconv.Itoa(e.expansion.reads)
	r := Read{Pos: pos, Steps: e.step, Branches: e.branch, active: e.reach(), valid: ok, source: src, index: idx, length: n, elem: elem,
		Active: e.symbol(name+"active", types.Bool), Valid: e.symbol(name+"valid", types.Bool), Source: e.symbol(name+"src", subset.Reference)}
	var values []term
	if n.text != "" {
		r.Length = e.symbol(name+"len", types.Int)
	}
	if idx.text != "" {
		r.Index = Symbol{name + "index", idx.bits, types.Int}
		for j, f := range leaves {
			s := e.symbol(name+"v"+strconv.Itoa(j), f.Kind)
			r.Values = append(r.Values, s)
			values = append(values, term{s.Name, s.Bits})
		}
	}
	e.trace.Reads = append(e.trace.Reads, r)
	// A skipped operation imposes no obligation. Previous checks are kept
	// separate from branch indices and survive leaving a short-circuit RHS.
	// Use the fresh symbols so nested guards are not copied into every
	// subsequent prefix. Both are definitions, never free assumptions.
	e.safety = append(e.safety, "(=> "+r.Active.Name+" "+r.Valid.Name+")")
	return values, nil
}

func (e *Encoder) deref(ref term, elem types.Type, pos token.Pos) ([]term, error) {
	leaves, err := subset.Leaves(subset.Place{}, elem)
	if err != nil {
		return nil, err
	}
	ref = e.defs.define(ref)
	_, err = e.access(pos, ref, term{}, term{}, "(distinct "+ref.text+" "+e.number(0)+")", elem, nil)
	if err != nil {
		return nil, err
	}
	// The source is shared by every projected field, including under
	// further dereferences where repeating its expression could explode.
	id := e.trace.Reads[len(e.trace.Reads)-1].Source
	return e.lookup(term{id.Name, id.Bits}, elem, false, leaves), nil
}

func (e *Encoder) index(ctx context.Context, x *ast.IndexExpr, c *contract.Condition) ([]term, error) {
	if c == nil {
		if s := e.local(x.X); s != nil {
			return e.load(ctx, s, x)
		}
	}
	ref, err := e.expr(ctx, x.X, c)
	if err != nil {
		return nil, err
	}
	i, err := e.expr(ctx, x.Index, c)
	if err != nil {
		return nil, err
	}
	t := e.typeOf(x.X, c)
	ref = e.defs.define(ref)
	i = e.defs.define(i)
	n := e.defs.define(e.length(ref, t))
	ok := e.inBounds(i, n)
	elem := t.Underlying().(*types.Slice).Elem()
	leaves, err := subset.Leaves(subset.Place{}, elem)
	if err != nil {
		return nil, err
	}
	return e.access(x.Lbrack, ref, i, n, ok, elem, leaves)
}

func (e *Encoder) inBounds(i, n term) string {
	width := max(i.bits, n.bits)
	ge, lt := "bvsge", "bvslt"
	if e.linear {
		ge, lt = ">=", "<"
	}
	return fmt.Sprintf("(and (%s %s %s) (%s %s %s))", ge, i.extend(width), e.zero(types.Int).extend(width), lt, i.extend(width), n.extend(width))
}

func (e *Encoder) typeOf(x ast.Expr, c *contract.Condition) types.Type {
	if c != nil {
		return c.GoTypes[x]
	}
	return e.fn.Package.TypesInfo.TypeOf(x)
}
