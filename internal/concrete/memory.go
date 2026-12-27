package concrete

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"math/big"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

// An Access is an attempted memory operation. Local is empty for input
// observations, where an empty Index denotes a dereference.
// An index in a contract can exceed int64, even on a 32-bit target.
type Access struct {
	Pos       token.Pos
	Source    int64
	Index     string
	Length    int64
	Failed    bool
	Local     subset.LocalOp
	Iteration string // zero-based counter, only for the loop's final attempt
	Value     int64  // local store operand or successful load
}

func (a *Access) Error() string {
	if a.Local == subset.Allocate {
		return fmt.Sprintf("make: negative slice length %d", a.Length)
	}
	if a.Index == "" {
		return "nil pointer dereference"
	}
	if a.Iteration != "" {
		return fmt.Sprintf("iteration %s: index %s out of bounds for length %d", a.Iteration, a.Index, a.Length)
	}
	return fmt.Sprintf("index %s out of bounds for length %d", a.Index, a.Length)
}

type Element struct {
	Source, Index int64
}

type memory struct {
	values     []Value
	objects    map[int64]subset.Source
	elements   map[Element][]Value
	locals     map[int64]*localSlice
	iterations int64
}

func Reference(id int64) Value { return Value{Kind: subset.Reference, Int: id} }

// Replay checks the conjunction at entry and one selected goal. A negative
// goal checks only the requires lines. The snapshot is sparse at every length.
func Replay(ctx context.Context, f targets.Function, inputs []Value, elements map[Element][]Value, goal int) (Execution, error) {
	if f.IntBits != 32 && f.IntBits != 64 || goal >= len(f.Goals) {
		return Execution{}, fmt.Errorf("invalid replay target")
	}
	return interpret(ctx, f, inputs, elements, f.IntBits, goal)
}

func scalar(v Value, kind types.BasicKind, bits int) (operand, error) {
	switch {
	case kind == types.Int && v == Integer(v.Int) && signed(v.Int, bits) == v.Int:
		return operand{kind: kind, n: big.NewInt(v.Int)}, nil
	case kind == types.Bool && v == Boolean(v.Bool):
		return boolean(v.Bool), nil
	case kind == types.String && v == String(v.Bytes):
		return operand{kind: kind, s: v.Bytes}, nil
	case kind == subset.Reference && v == Reference(v.Int):
		return operand{kind: kind, ref: v.Int}, nil
	}
	return operand{}, fmt.Errorf("invalid %d-bit input %+v", bits, v)
}

func (m *memory) initialize(ctx context.Context, f targets.Function, bits int, vars map[subset.Place]operand) error {
	leaves, sources, err := subset.Snapshot(f.Inputs)
	if err != nil {
		return err
	}
	if len(m.values) != len(leaves) {
		return fmt.Errorf("got %d input leaves, want %d", len(m.values), len(leaves))
	}
	for i, leaf := range leaves {
		if err := ctx.Err(); err != nil {
			return err
		}
		v, err := scalar(m.values[i], leaf.Kind, bits)
		if err != nil {
			return fmt.Errorf("invalid input for %s%s: %w", leaf.Place.Root.Name(), leaf.Place.Path, err)
		}
		if i < len(f.Inputs) {
			vars[leaf.Place] = v
		}
	}
	m.objects = make(map[int64]subset.Source, len(sources))
	for _, s := range sources {
		id := m.values[s.Slot].Int
		if id != 0 && id != int64(s.Slot+1) {
			return fmt.Errorf("invalid source %d", id)
		}
		if s.Slice {
			n := m.values[s.Start].Int
			if n < 0 || id == 0 && n != 0 {
				return fmt.Errorf("invalid slice length %d", n)
			}
		}
		if id != 0 {
			m.objects[id] = s
		}
	}
	for k, v := range m.elements {
		s, ok := m.objects[k.Source]
		if !ok || !s.Slice || k.Index < 0 || k.Index >= m.values[s.Start].Int {
			return fmt.Errorf("invalid sparse index %+v", k)
		}
		fields, err := subset.Leaves(subset.Place{}, s.Elem)
		if err != nil {
			return err
		}
		if len(fields) != len(v) {
			return fmt.Errorf("wrong element shape")
		}
		for i, field := range fields {
			if _, err := scalar(v[i], field.Kind, bits); err != nil {
				return err
			}
		}
	}
	return nil
}

// Values have already been checked against the snapshot layout.
func unpack(t types.Type, values *[]Value) operand {
	if fields, ok := t.Underlying().(*types.Struct); ok {
		var out operand
		for f := range fields.Fields() {
			out.fields = append(out.fields, unpack(f.Type(), values))
		}
		return out
	}
	v := (*values)[0]
	*values = (*values)[1:]
	out, _ := scalar(v, v.Kind, 64)
	return out
}

func (e evaluator) record(a Access) error {
	if e.trace != nil {
		*e.trace = append(*e.trace, a)
	}
	if a.Failed {
		return &a
	}
	return nil
}

func (e evaluator) deref(v operand, pos token.Pos) (operand, error) {
	if err := e.record(Access{Pos: pos, Source: v.ref, Failed: v.ref == 0}); err != nil {
		return operand{}, err
	}
	s := e.memory.objects[v.ref]
	data := e.memory.values[s.Start:s.End]
	return unpack(s.Elem, &data), nil
}

func (e evaluator) length(v operand) int64 {
	if v.ref == 0 {
		return 0
	}
	if s := e.memory.locals[v.ref]; s != nil {
		return s.length
	}
	return e.memory.values[e.memory.objects[v.ref].Start].Int
}

func (e evaluator) index(x *ast.IndexExpr) (operand, error) {
	base, err := e.expr(x.X)
	if err != nil {
		return operand{}, err
	}
	index, err := e.expr(x.Index)
	if err != nil {
		return operand{}, err
	}
	n := e.length(base)
	i := index.n
	a := Access{Pos: x.Lbrack, Source: base.ref, Index: i.String(), Length: n, Failed: i.Sign() < 0 || i.Cmp(big.NewInt(n)) >= 0}
	if s := e.memory.locals[base.ref]; s != nil {
		a.Local = subset.Load
		if !a.Failed {
			a.Value = s.get(i.Int64())
		}
		return e.integer(big.NewInt(a.Value)), e.record(a)
	}
	if err := e.record(a); err != nil {
		return operand{}, err
	}
	elem := e.memory.objects[base.ref].Elem
	data, found := e.memory.elements[Element{base.ref, i.Int64()}]
	if !found {
		// Unobserved cells are completed with zero values. Exact replay also
		// checks that every executed observation was present in the model.
		return zero(elem), nil
	}
	return unpack(elem, &data), nil
}

func (e evaluator) selection(x *ast.SelectorExpr) (operand, error) {
	base, err := e.expr(x.X)
	if err != nil {
		return operand{}, err
	}
	var t types.Type
	if e.info != nil {
		t = e.info.TypeOf(x.X)
	} else {
		t = e.types[x.X]
	}
	if ptr, ok := t.Underlying().(*types.Pointer); ok {
		base, err = e.deref(base, x.Sel.Pos())
		if err != nil {
			return operand{}, err
		}
		t = ptr.Elem()
	}
	fields := t.Underlying().(*types.Struct)
	for i := range fields.NumFields() {
		if fields.Field(i) == e.uses[x.Sel] {
			return base.fields[i], nil
		}
	}
	return operand{}, fmt.Errorf("missing selector %s", x.Sel.Name)
}
