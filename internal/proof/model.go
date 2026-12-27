package proof

import (
	"context"
	"fmt"
	"go/types"
	"math"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/formula"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/witness"
)

func variables(e *formula.Encoder) []solver.Variable {
	vars := make([]solver.Variable, 0, len(e.Inputs)+1)
	for _, s := range e.Inputs {
		vars = append(vars, solver.Variable{Name: s.Name, Width: s.Bits})
	}
	return append(vars, solver.Variable{Name: e.Output.Name, Width: e.Output.Bits})
}

// Keep the model's output for independent replay, even if it is inconsistent
// with the return expression. Never truncate an out-of-range model value.
func candidate(ctx context.Context, p Pair, e *formula.Encoder, model map[string]solver.Value) (*witness.Candidate, error) {
	count := len(e.Inputs) + 1
	if len(model) != count {
		return nil, fmt.Errorf("proof: got %d model values, want %d", len(model), count)
	}
	values := make([]concrete.Value, count)
	for i := range values {
		v := e.Output
		if i < len(e.Inputs) {
			v = e.Inputs[i]
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		x, ok := model[v.Name]
		if !ok {
			return nil, fmt.Errorf("proof: missing model value for %s", v.Name)
		}
		switch {
		case v.Kind == types.Bool && x.Int == nil:
			values[i] = concrete.Boolean(x.Bool)
		case v.Kind == types.String && x.Int != nil && x.Int.IsInt64() && !x.Bool:
			s, ok := e.StringValue(x.Int.Int64())
			if !ok {
				return nil, fmt.Errorf("proof: invalid string label for %s", v.Name)
			}
			values[i] = concrete.String(s)
		case v.Kind == types.Int && x.Int != nil && x.Int.IsInt64() && !x.Bool:
			n := x.Int.Int64()
			if v.Bits == 32 && (n < math.MinInt32 || n > math.MaxInt32) {
				return nil, fmt.Errorf("proof: %s outside int32", v.Name)
			}
			values[i] = concrete.Integer(n)
		default:
			return nil, fmt.Errorf("proof: invalid model value for %s", v.Name)
		}
	}
	last := len(values) - 1
	return &witness.Candidate{Goal: p.Goal, Path: p.Path, Inputs: values[:last], Result: values[last]}, nil
}
