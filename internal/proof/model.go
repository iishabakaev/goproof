package proof

import (
	"context"
	"fmt"
	"go/types"
	"math"
	"slices"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/formula"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/witness"
)

type modelLayout struct {
	encoder *formula.Encoder
	kind    Kind
	reads   []formula.Read
	vars    []solver.Variable
}

// A failed read in the body has no output tuple. At a normal return we
// retain all the solver's results, including those not mentioned in Q.
func layout(e *formula.Encoder, kind Kind, traces ...formula.Trace) modelLayout {
	m := modelLayout{encoder: e, kind: kind}
	add := func(symbols []formula.Symbol) {
		for _, s := range symbols {
			m.vars = append(m.vars, solver.Variable{Name: s.Name, Width: s.Bits})
		}
	}
	add(e.Inputs)
	if kind == Violation {
		add(e.Outputs)
	}
	for _, t := range traces {
		m.reads = append(m.reads, t.Reads...)
		for _, r := range t.Reads {
			add(r.Symbols())
		}
	}
	return m
}

// A solver may choose MaxInt for a completely unconstrained positive
// length. Try to find a realizable example before replay. A negative answer
// to the restricted query must never turn the original SAT into a proof.
func (m modelLayout) query(ctx context.Context, r *Result, solve Solve, q Query) (solver.Result, error) {
	q.Variables = m.vars
	a, err := r.query(ctx, solve, q)
	if err != nil || a.Status != solver.Sat {
		return a, err
	}
	bounds := m.encoder.WitnessBounds(func(name string) int64 {
		if v := a.Values[name].Int; v != nil && v.IsInt64() {
			return v.Int64()
		}
		return 0
	})
	if bounds != "" {
		q.Formula += bounds
		b, err := r.query(ctx, solve, q)
		if err != nil || b.Status != solver.Unsat {
			return b, err
		}
	}
	return a, nil
}

func (m modelLayout) candidate(ctx context.Context, p Pair, model map[string]solver.Value) (*witness.Candidate, error) {
	if len(model) != len(m.vars) {
		return nil, fmt.Errorf("proof: got %d model values, want %d", len(model), len(m.vars))
	}
	for _, v := range m.vars {
		x, ok := model[v.Name]
		if !ok || (x.Int == nil) != (v.Width == 0) || x.Int != nil && x.Bool {
			return nil, fmt.Errorf("proof: invalid or missing model value for %s", v.Name)
		}
	}
	c := &witness.Candidate{Goal: p.Goal, Path: p.Path}
	var err error
	c.Inputs, err = m.decode(ctx, model, m.encoder.Inputs)
	if err != nil {
		return nil, err
	}
	if m.kind == Violation {
		c.Results, err = m.decode(ctx, model, m.encoder.Outputs)
		if err != nil {
			return nil, err
		}
	}
	fault := false
	for _, r := range m.reads {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !model[r.Active.Name].Bool {
			continue
		}
		id := model[r.Source.Name].Int
		if !id.IsInt64() {
			return nil, fmt.Errorf("invalid read source")
		}
		a := concrete.Access{Pos: r.Pos, Source: id.Int64(), Failed: !model[r.Valid.Name].Bool, Local: r.Local}
		if r.Local != "" {
			// A local event states an exact result of execution. It cannot
			// supply any of the sparse input data used to replay it.
			fields := []formula.Symbol{r.Length}
			if r.Index.Name != "" {
				fields = append(fields, r.Index, r.Value)
			}
			if r.Iteration.Name != "" {
				fields = append(fields, r.Iteration)
			}
			values, err := m.decode(ctx, model, fields)
			if err != nil {
				return nil, err
			}
			a.Length = values[0].Int
			if r.Index.Name != "" {
				a.Index, a.Value = values[1].Text(), values[2].Int
			}
			if r.Iteration.Name != "" {
				a.Iteration = values[3].Text()
			}
		} else if r.Index.Name != "" {
			i, n := model[r.Index.Name].Int, model[r.Length.Name].Int
			if !n.IsInt64() || n.Sign() < 0 {
				return nil, fmt.Errorf("invalid read length")
			}
			a.Index, a.Length = i.String(), n.Int64()
			if !a.Failed {
				if i.Sign() < 0 || i.Cmp(n) >= 0 {
					return nil, fmt.Errorf("invalid observed index")
				}
				key := concrete.Element{Source: a.Source, Index: i.Int64()}
				values, err := m.decode(ctx, model, r.Values)
				if err != nil {
					return nil, err
				}
				if old, ok := c.Elements[key]; ok && !slices.Equal(old, values) {
					return nil, fmt.Errorf("inconsistent element %+v", key)
				}
				if c.Elements == nil {
					c.Elements = make(map[concrete.Element][]concrete.Value)
				}
				c.Elements[key] = values
			}
		}
		c.Reads = append(c.Reads, a)
		if a.Failed && m.kind == Safety {
			if fault || r.Steps > len(p.Path.Steps) || r.Branches > len(p.Path.Branches) {
				return nil, fmt.Errorf("inconsistent failure prefix")
			}
			fault = true
			c.Path.Return = nil
			c.Path.Steps = c.Path.Steps[:r.Steps]
			c.Path.Branches = c.Path.Branches[:r.Branches]
		}
	}
	if m.kind == Safety && !fault {
		return nil, fmt.Errorf("no failing body read in model")
	}
	return c, nil
}

func (m modelLayout) decode(ctx context.Context, model map[string]solver.Value, symbols []formula.Symbol) ([]concrete.Value, error) {
	values := make([]concrete.Value, len(symbols))
	for i, v := range symbols {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		x := model[v.Name]
		switch {
		case v.Kind == types.Bool:
			values[i] = concrete.Boolean(x.Bool)
		case v.Kind == types.String && x.Int.IsInt64():
			s, ok := m.encoder.StringValue(x.Int.Int64())
			if !ok {
				return nil, fmt.Errorf("proof: invalid string label for %s", v.Name)
			}
			values[i] = concrete.String(s)
		case v.Kind == subset.Reference && x.Int.IsInt64():
			values[i] = concrete.Reference(x.Int.Int64())
		case v.Kind == types.Int && x.Int.IsInt64():
			n := x.Int.Int64()
			if v.Bits == 32 && (n < math.MinInt32 || n > math.MaxInt32) {
				return nil, fmt.Errorf("proof: %s outside int32", v.Name)
			}
			values[i] = concrete.Integer(n)
		default:
			return nil, fmt.Errorf("proof: invalid model value for %s", v.Name)
		}
	}
	return values, nil
}
