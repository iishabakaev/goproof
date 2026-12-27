package formula

import (
	"context"
	"fmt"
	"go/ast"

	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

type expansion struct {
	targets.CallBudget
	work, reads, leaves, limits int
}

func (e *Encoder) call(ctx context.Context, x *ast.CallExpr) ([][]term, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g := e.fn.Callee(x)
	if g == nil || g.Status != targets.Ready || e.defs == nil {
		return nil, e.fn.CallError(x, "missing call context")
	}
	if err := e.expansion.Enter(e.fn, x); err != nil {
		return nil, err
	}
	defer e.expansion.Leave()
	args, err := e.list(ctx, x.Args)
	if err != nil {
		return nil, err
	}
	if len(args) != g.Signature.Params().Len() {
		return nil, fmt.Errorf("wrong argument count")
	}
	// Share the root's symbol allocator, give each call its own bindings
	// and freeze each actual once before checking any requires.
	child := *e
	child.fn, child.inlined = *g, true
	child.names = make(map[subset.Place]term, len(g.Inputs))
	for i, arg := range args {
		param := g.Signature.Params().At(i)
		for _, v := range arg {
			j := len(child.names)
			if j >= len(g.Inputs) || g.Inputs[j].Place.Root != param {
				return nil, fmt.Errorf("wrong argument shape")
			}
			child.names[g.Inputs[j].Place] = e.defs.define(v)
		}
	}
	if len(child.names) != len(g.Inputs) {
		return nil, fmt.Errorf("missing argument leaves")
	}
	// Calls inside g were already checked for every input satisfying g's
	// preconditions. Here we owe just the direct calls in the root body.
	if !e.inlined {
		for _, r := range g.Requires {
			if e.CheckCall == nil {
				return nil, e.fn.CallError(x, "unchecked precondition")
			}
			check := child
			check.trace = &Trace{}
			// A requires expression may itself introduce lets referring to
			// observations local to this one push/pop. Fork the prefix.
			check.defs = &bindings{count: e.defs.count}
			check.defs.prefix.WriteString(e.defs.prefix.String())
			p, err := check.condition(ctx, r.Checked)
			if err != nil {
				return nil, err
			}
			test := conjunction([]string{e.reach(), "(not " + p + ")"})
			// Argument evaluation and all earlier reads must have succeeded.
			local := e.seal()
			local.Reads = append(local.Reads[:len(local.Reads):len(local.Reads)], check.trace.Reads...)
			local.script += check.seal().script
			if err := e.CheckCall(x, r, check.defs.wrap(test), local); err != nil {
				return nil, err
			}
		}
	}

	// Each checked helper has disjoint, exhaustive paths on its domain.
	// Use the first as the default and share each later guard across all
	// leaves of the tuple. No free outputs or postcondition axioms.
	var merged []term
	count := 0
	err = paths.Walk(ctx, *g, func(p paths.Path) error {
		const maxWork = 1 << 16
		e.expansion.work += 1 + len(p.Steps) + len(g.Inputs) + len(g.Outputs)
		if e.expansion.work > maxWork {
			return e.fn.CallError(x, fmt.Sprintf("call expansion work limit %d", maxWork))
		}
		frame := child
		first := len(e.trace.Reads)
		if err := frame.steps(ctx, p); err != nil {
			return err
		}
		values, err := frame.results(ctx, p.Return.Results)
		if err != nil {
			return err
		}
		// An expanded helper is already proven safe on these arguments.
		// Its common prefixes occur in multiple syntactic paths. Retain
		// observations from just the selected path, once, for replay.
		if len(e.trace.Reads) > first {
			active := e.defs.define(term{conjunction([]string{e.reach(), conjunction(frame.conditions)}), 0})
			for i := first; i < len(e.trace.Reads); i++ {
				r := &e.trace.Reads[i]
				r.active = "(and " + active.text + " " + r.active + ")"
			}
		}
		if count == 0 {
			merged = values
		} else {
			guard := e.defs.define(term{conjunction(frame.conditions), 0})
			for i, v := range values {
				if err := ctx.Err(); err != nil {
					return err
				}
				if v != merged[i] {
					merged[i] = e.defs.define(term{"(ite " + guard.text + " " + v.text + " " + merged[i].text + ")", v.bits})
				}
			}
		}
		count++
		return ctx.Err()
	})
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("no return paths for %s", g.Decl.Name)
	}
	outputs := make([][]term, g.Signature.Results().Len())
	j := 0
	for i := range outputs {
		result := g.Signature.Results().At(i)
		for j < len(merged) && g.Outputs[j].Place.Root == result {
			outputs[i] = append(outputs[i], e.defs.define(merged[j]))
			j++
		}
	}
	if j != len(merged) {
		return nil, fmt.Errorf("wrong call result shape")
	}
	return outputs, nil
}
