package subset

import (
	"go/types"
	"slices"
)

// Source describes one immutable input snapshot. Its handle is Slot+1 or
// zero for nil. [Start,End) contains a pointer's target or a slice's length.
// Independent snapshots may have identical contents, even at every observed
// index. Aliasing cannot be distinguished without writes or address equality.
type Source struct {
	Slot, Start, End int
	Slice            bool
	Elem             types.Type
}

// Snapshot puts the original input leaves first. Expanding one level at a
// time keeps each target contiguous, including targets with reference fields.
// Signature has already ruled out recursive or over-budget expansions.
func Snapshot(inputs []Leaf) ([]Leaf, []Source, error) {
	leaves := slices.Clone(inputs)
	var sources []Source
	for i := 0; i < len(leaves); i++ {
		f := leaves[i]
		if f.Kind != Reference {
			continue
		}
		s := Source{Slot: i, Start: len(leaves)}
		if sl, ok := f.Ref.Underlying().(*types.Slice); ok {
			s.Slice, s.Elem = true, sl.Elem()
			leaves = append(leaves, Leaf{Place: f.Place, Kind: types.Int})
		} else {
			s.Elem = f.Ref.Underlying().(*types.Pointer).Elem()
			target, err := Leaves(f.Place, s.Elem)
			if err != nil {
				return nil, nil, err
			}
			leaves = append(leaves, target...)
		}
		s.End = len(leaves)
		sources = append(sources, s)
	}
	return leaves, sources, nil
}
