package proof

import (
	"context"
	"fmt"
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
func candidate(ctx context.Context, p Pair, vars []solver.Variable, model map[string]solver.Value) (*witness.Candidate, error) {
	if len(model) != len(vars) {
		return nil, fmt.Errorf("proof: got %d model values, want %d", len(model), len(vars))
	}
	values := make([]concrete.Value, len(vars))
	for i, v := range vars {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		x, ok := model[v.Name]
		if !ok {
			return nil, fmt.Errorf("proof: missing model value for %s", v.Name)
		}
		switch {
		case v.Width == 0 && x.Int == nil:
			values[i] = concrete.Boolean(x.Bool)
		case v.Width != 0 && x.Int != nil && x.Int.IsInt64():
			n := x.Int.Int64()
			if v.Width == 32 && (n < math.MinInt32 || n > math.MaxInt32) {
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
