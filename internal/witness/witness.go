// Package witness checks model candidates against concrete Go execution.
package witness

import (
	"context"
	"fmt"
	"go/token"
	"go/types"
	"strings"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/targets"
)

type Model int

const (
	Exact Model = iota
	Approximate
)

type Candidate struct {
	Goal   targets.Key
	Path   paths.Path
	Inputs []concrete.Value // scalar leaves in targets.Function.Inputs order
	Result concrete.Value
}

// Input preserves one parameter or direct field. Fields is non-nil for
// structures, including empty ones. Only scalars use Value.
type Input struct {
	Name   string
	Value  concrete.Value
	Fields []Input
}

// Text renders a value in declaration order. String values use Go quoting.
func (in Input) Text() string {
	if in.Fields == nil {
		return in.Value.Text()
	}
	parts := make([]string, len(in.Fields))
	for i, field := range in.Fields {
		parts[i] = field.Name + ": " + field.Text()
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// Reassemble the checked input layout in the same depth-first order.
func input(v *types.Var, values *[]concrete.Value) Input {
	in := Input{Name: v.Name()}
	if fields, ok := v.Type().Underlying().(*types.Struct); ok {
		in.Fields = make([]Input, 0, fields.NumFields())
		for field := range fields.Fields() {
			in.Fields = append(in.Fields, input(field, values))
		}
	} else {
		in.Value = (*values)[0]
		*values = (*values)[1:]
	}
	return in
}

type Witness struct {
	Goal                    targets.Key // includes the function name
	Condition               string
	ConditionPos, ReturnPos token.Position
	Inputs                  []Input
	Path                    paths.Path
	Result                  concrete.Value
}

type Status string

const (
	Violated Status = "Violated"
	Unknown  Status = "Unknown"
	Error    Status = "Error"
)

type Result struct {
	Status  Status
	Witness *Witness // only for Violated
	Reason  error    // only for rejected candidates
}

// Check replays a candidate on the same checked tree that supplied its path.
// Cancellation leaves the goal open regardless of model precision.
func Check(ctx context.Context, f targets.Function, c Candidate, model Model) Result {
	w, err := replay(ctx, f, c)
	if cause := ctx.Err(); cause != nil {
		return Result{Status: Unknown, Reason: cause}
	}
	if err != nil {
		status := Error
		if model == Approximate {
			status = Unknown
		}
		return Result{Status: status, Reason: err}
	}
	return Result{Status: Violated, Witness: w}
}

func replay(ctx context.Context, f targets.Function, c Candidate) (*Witness, error) {
	// Evaluate validates arity, canonical values and signed ranges before execution.
	e, err := concrete.Evaluate(ctx, f, c.Inputs)
	if err != nil {
		return nil, err
	}
	for i, ok := range e.Requires {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("false requires at %v", f.Requires[i].Position)
		}
	}
	if len(e.Path) != len(c.Path.Branches) {
		return nil, fmt.Errorf("claimed %d branches, executed %d", len(c.Path.Branches), len(e.Path))
	}
	path := paths.Path{Return: e.Return}
	for i, b := range e.Path {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		actual := paths.Branch{Cond: b.If.Cond, Taken: b.Taken}
		if c.Path.Branches[i] != actual {
			return nil, fmt.Errorf("branch %d differs from execution", i+1)
		}
		path.Branches = append(path.Branches, actual)
	}
	if e.Return != c.Path.Return {
		return nil, fmt.Errorf("different return statement reached")
	}
	if e.Result != c.Result {
		return nil, fmt.Errorf("claimed result %+v, got %+v", c.Result, e.Result)
	}
	for i, g := range f.Goals {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if g.Key != c.Goal {
			continue
		}
		if e.Ensures[i] {
			return nil, fmt.Errorf("ensures holds at %v", g.Position)
		}
		w := &Witness{Goal: g.Key, Condition: g.Directive.Expr, ConditionPos: g.Position,
			ReturnPos: f.Package.FileSet.PositionFor(e.Return.Pos(), false), Path: path, Result: e.Result}
		values := c.Inputs
		for param := range f.Signature.Params().Variables() {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			w.Inputs = append(w.Inputs, input(param, &values))
		}
		return w, nil
	}
	return nil, fmt.Errorf("unknown goal %+v", c.Goal)
}
