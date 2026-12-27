// Package witness checks model candidates against concrete Go execution.
package witness

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/directive"
	"github.com/iishabakaev/goproof/internal/paths"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

type Model int

const (
	Exact Model = iota
	Approximate
)

// Candidate preserves the solver's leaf values and claimed source path.
type Candidate struct {
	Goal     targets.Key
	Path     paths.Path
	Inputs   []concrete.Value // unrolled input snapshot
	Reads    []concrete.Access
	Elements map[concrete.Element][]concrete.Value
	Results  []concrete.Value // scalar leaves in targets.Function.Outputs order
}

// Input preserves one parameter, result or direct field. Fields is non-nil for
// structures, including empty ones. Only scalars use Value.
type Input struct {
	Name    string
	Value   concrete.Value
	Fields  []Input
	Pointer *Input
	Slice   *Slice
}

type Slice struct {
	Length   int64
	Elements []Input // sorted index names
}

// Text renders a value in declaration order. String values use Go quoting.
func (in Input) Text() string {
	if in.Pointer != nil {
		return "&(" + in.Pointer.Text() + ")"
	}
	if in.Slice != nil {
		var entries []string
		for _, v := range in.Slice.Elements {
			entries = append(entries, v.Name+": "+v.Text())
		}
		return fmt.Sprintf("slice(len=%d){%s}", in.Slice.Length, strings.Join(entries, ", "))
	}
	if in.Value.Kind == subset.Reference {
		return "nil"
	}
	if in.Fields == nil {
		return in.Value.Text()
	}
	parts := make([]string, len(in.Fields))
	for i, field := range in.Fields {
		parts[i] = field.Name + ": " + field.Text()
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// Reassemble the checked value layout in the same depth-first order.
type snapshot struct {
	inputs   []concrete.Value
	sources  map[int64]subset.Source
	elements map[concrete.Element][]concrete.Value
}

func (s snapshot) input(name string, t types.Type, values *[]concrete.Value) Input {
	in := Input{Name: name}
	if fields, ok := t.Underlying().(*types.Struct); ok {
		in.Fields = make([]Input, 0, fields.NumFields())
		for field := range fields.Fields() {
			in.Fields = append(in.Fields, s.input(field.Name(), field.Type(), values))
		}
		return in
	}
	v := (*values)[0]
	*values = (*values)[1:]
	in.Value = v
	if v.Kind != subset.Reference || v.Int == 0 {
		return in
	}
	src := s.sources[v.Int]
	data := s.inputs[src.Start:src.End]
	if !src.Slice {
		target := s.input("", src.Elem, &data)
		in.Pointer = &target
		return in
	}
	in.Slice = &Slice{Length: data[0].Int}
	var indices []int64
	for key := range s.elements {
		if key.Source == v.Int {
			indices = append(indices, key.Index)
		}
	}
	slices.Sort(indices)
	for _, i := range indices {
		data := s.elements[concrete.Element{Source: v.Int, Index: i}]
		in.Slice.Elements = append(in.Slice.Elements, s.input(strconv.FormatInt(i, 10), src.Elem, &data))
	}
	return in
}

func (s snapshot) tuple(vars *types.Tuple, values []concrete.Value) []Input {
	var out []Input
	for v := range vars.Variables() {
		out = append(out, s.input(v.Name(), v.Type(), &values))
	}
	return out
}

// ErrSliceSize rejects an unrealizable counterexample without restricting
// the symbolic length domain or attempting an allocation on the host.
var ErrSliceSize = errors.New("slice exceeds target address space")

func (c Candidate) snapshot(f targets.Function) (snapshot, error) {
	_, sources, err := subset.Snapshot(f.Inputs)
	if err != nil {
		return snapshot{}, err
	}
	s := snapshot{inputs: c.Inputs, sources: map[int64]subset.Source{}, elements: c.Elements}
	// Sources are in parent-first order. Hidden values behind nil pointers
	// are not part of the concrete input.
	hidden := make([]bool, len(c.Inputs))
	for _, src := range sources {
		if hidden[src.Slot] || c.Inputs[src.Slot].Int == 0 {
			for i := src.Start; i < src.End; i++ {
				hidden[i] = true
			}
			continue
		}
		if src.Slice {
			n := c.Inputs[src.Start].Int
			size := f.Package.TypesSizes.Sizeof(src.Elem)
			maxBytes := uint64(1)<<f.IntBits - 1
			if n > 0 && uint64(size) > maxBytes/uint64(n) {
				return snapshot{}, fmt.Errorf("%w: length %d, element size %d", ErrSliceSize, n, size)
			}
		}
		s.sources[int64(src.Slot+1)] = src
	}
	return s, nil
}

type Failure struct {
	Phase    string
	Position token.Position
	Access   concrete.Access
}

func (f Failure) Error() string {
	return fmt.Sprintf("%s at %s: %s", f.Phase, f.Position, f.Access.Error())
}

// Witness carries independently replayed values and physical positions.
type Witness struct {
	Goal                    targets.Key // includes the function name
	Condition               string
	ConditionPos, ReturnPos token.Position
	Inputs                  []Input
	Path                    paths.Path
	Results                 []Input // one complete value per named result
	Failure                 *Failure
	Safe                    bool
}

func (w *Witness) Label() string {
	if w.Safe {
		return "safe"
	}
	return w.Condition
}

// ResultText formats the complete tuple in signature order.
func (w *Witness) ResultText() string {
	parts := make([]string, len(w.Results))
	for i, r := range w.Results {
		parts[i] = r.Name + "=" + r.Text()
	}
	return strings.Join(parts, " ")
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
		if model == Approximate || errors.Is(err, ErrSliceSize) || errors.Is(err, concrete.ErrReplayLimit) {
			status = Unknown
		}
		return Result{Status: status, Reason: err}
	}
	return Result{Status: Violated, Witness: w}
}

func replay(ctx context.Context, f targets.Function, c Candidate) (*Witness, error) {
	index := slices.IndexFunc(f.Goals, func(g targets.Condition) bool { return g.Key == c.Goal })
	if index < 0 {
		return nil, fmt.Errorf("unknown goal %+v", c.Goal)
	}
	e, err := c.evaluate(ctx, f, index)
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
	path := paths.Path{Steps: e.Steps, Return: e.Return}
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
	if !slices.Equal(e.Steps, c.Path.Steps) {
		return nil, fmt.Errorf("statement order differs from execution")
	}
	if !slices.Equal(e.Results, c.Results) {
		return nil, fmt.Errorf("claimed results %+v, got %+v", c.Results, e.Results)
	}
	g := f.Goals[index]
	w := &Witness{Goal: g.Key, Condition: g.Directive.Expr, ConditionPos: g.Position, Path: path, Safe: g.Directive.Kind == directive.Safe}
	s, err := c.snapshot(f)
	if err != nil {
		return nil, err
	}
	w.Inputs = s.tuple(f.Signature.Params(), c.Inputs)
	position := func(pos token.Pos) token.Position { return f.Package.FileSet.PositionFor(pos, false) }
	if e.BodyFailure != nil {
		w.Failure = &Failure{"body", position(e.BodyFailure.Pos), *e.BodyFailure}
		return w, nil
	}
	if e.Ensures[index] {
		return nil, fmt.Errorf("ensures holds at %v", g.Position)
	}
	w.ReturnPos = position(e.Return.Pos())
	w.Results = s.tuple(f.Signature.Results(), e.Results)
	if a := e.GoalFailures[index]; a != nil {
		w.Failure = &Failure{"ensures", position(a.Pos), *a}
	}
	return w, nil
}

func (c Candidate) evaluate(ctx context.Context, f targets.Function, goal int) (concrete.Execution, error) {
	e, err := concrete.Replay(ctx, f, c.Inputs, c.Elements, goal)
	if err != nil {
		return e, err
	}
	if !slices.Equal(e.Reads, c.Reads) {
		return e, fmt.Errorf("claimed reads %+v differ from execution %+v", c.Reads, e.Reads)
	}
	used := map[concrete.Element]bool{}
	for _, a := range e.Reads {
		if a.Local == "" && a.Index != "" && !a.Failed {
			i, err := strconv.ParseInt(a.Index, 10, 64)
			if err != nil {
				return e, err
			}
			key := concrete.Element{Source: a.Source, Index: i}
			if _, ok := c.Elements[key]; !ok {
				return e, fmt.Errorf("missing element %+v", key)
			}
			used[key] = true
		}
	}
	if len(used) != len(c.Elements) {
		return e, fmt.Errorf("unexpected sparse elements")
	}
	return e, nil
}

// Undefined reports an independently confirmed partial precondition.
type Undefined struct {
	Failure
	Directive token.Position
	Inputs    []Input
}

func (u *Undefined) Error() string {
	var parts []string
	for _, in := range u.Inputs {
		parts = append(parts, in.Name+"="+in.Text())
	}
	return fmt.Sprintf("undefined requires %s: %s, %s", u.Directive, u.Failure, strings.Join(parts, " "))
}

// CheckRequires deliberately does not require the failing line to be true.
// Only a different, defined false line can exclude the input.
func CheckRequires(ctx context.Context, f targets.Function, c Candidate) (*Undefined, error) {
	e, err := c.evaluate(ctx, f, -1)
	if err != nil {
		return nil, err
	}
	var failure *Undefined
	for i, ok := range e.Requires {
		if ok {
			continue
		}
		a := e.RequireFailures[i]
		if a == nil {
			return nil, fmt.Errorf("false requires at %v excludes claimed input", f.Requires[i].Position)
		}
		if failure == nil {
			failure = &Undefined{Failure: Failure{"requires", f.Package.FileSet.PositionFor(a.Pos, false), *a}, Directive: f.Requires[i].Position}
		}
	}
	if failure == nil {
		return nil, fmt.Errorf("no undefined requires")
	}
	s, err := c.snapshot(f)
	if err != nil {
		return nil, err
	}
	failure.Inputs = s.tuple(f.Signature.Params(), c.Inputs)
	return failure, ctx.Err()
}
