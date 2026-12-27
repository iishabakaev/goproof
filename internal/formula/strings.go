package formula

import (
	"context"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math/bits"
	"strconv"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
)

// Strings are only copied and compared for equality. In any execution,
// N input and observed leaves supply at most N distinct byte sequences besides
// the constants. Renaming those equivalence classes preserves every
// branch and goal. The inverse mapping gives concrete replay inputs.
type stringTable struct {
	labels map[string]int
	values []string
}

func (t *stringTable) add(s string) {
	if _, ok := t.labels[s]; !ok {
		t.labels[s] = len(t.values)
		t.values = append(t.values, s)
	}
}

func (e *Encoder) collectStrings(ctx context.Context, inputs []subset.Leaf) error {
	t := &e.strings
	t.labels = make(map[string]int)
	// Finish the shared constant alphabet before assigning representatives.
	// A repeated call or a diamond in the graph adds no new constants.
	seen := map[*ast.FuncDecl]bool{e.fn.Decl: true}
	work := []*targets.Function{&e.fn}
	for len(work) > 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		if err := t.collect(ctx, *f); err != nil {
			return err
		}
		for _, x := range f.Calls() {
			if err := ctx.Err(); err != nil {
				return err
			}
			g := f.Callee(x)
			if g == nil || g.Status != targets.Ready {
				return f.CallError(x, "missing dependency")
			}
			if !seen[g.Decl] {
				seen[g.Decl] = true
				work = append(work, g)
			}
		}
	}
	// Zero initialization is a known value in addition to the N classes
	// introduced by inputs. Its label depends on the literals above.
	t.add("")
	count := len(t.values)
	// Every observation in the root, including expanded calls and all
	// contract lines, consumes one unit per element leaf. Thus at most
	// maxReadLeaves additional independent strings can ever be observed.
	for _, source := range e.sources {
		if !source.Slice {
			continue
		}
		leaves, err := subset.Leaves(subset.Place{}, source.Elem)
		if err != nil {
			return err
		}
		hasString := false
		for _, l := range leaves {
			hasString = hasString || l.Kind == types.String
		}
		if hasString {
			count += maxReadLeaves
			break
		}
	}
	for _, leaf := range inputs {
		if leaf.Kind == types.String {
			count++
		}
	}
	for i := 1; len(t.values) < count; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		t.add("s" + strconv.Itoa(i))
	}
	return nil
}

func (t *stringTable) collect(ctx context.Context, f targets.Function) error {
	for node := range ast.Preorder(f.Decl.Body) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if expr, ok := node.(ast.Expr); ok {
			if v := f.Package.TypesInfo.Types[expr].Value; v != nil && v.Kind() == constant.String {
				t.add(constant.StringVal(v))
			}
		}
	}
	for _, list := range [][]targets.Condition{f.Requires, f.Goals} {
		for _, c := range list {
			if c.Checked == nil || c.Checked.Expr == nil {
				// Diagnose missing conditions lazily in goal order.
				continue
			}
			for node := range ast.Preorder(c.Checked.Expr) {
				if err := ctx.Err(); err != nil {
					return err
				}
				switch n := node.(type) {
				case *ast.BasicLit:
					if n.Kind == token.STRING {
						s, err := strconv.Unquote(n.Value)
						if err != nil {
							return err
						}
						t.add(s)
					}
				case *ast.Ident:
					if obj, ok := c.Checked.Uses[n].(*types.Const); ok && obj.Val().Kind() == constant.String {
						t.add(constant.StringVal(obj.Val()))
					}
				}
			}
		}
	}
	return nil
}

// StringValue rejects out-of-domain labels, including a forged result.
func (e *Encoder) StringValue(label int64) (string, bool) {
	if label < 0 || label >= int64(len(e.strings.values)) {
		return "", false
	}
	return e.strings.values[label], true
}

func (t *stringTable) width() int {
	// The exclusive upper bound itself must fit with a zero sign bit.
	return bits.Len(uint(len(t.values))) + 1
}

func (e *Encoder) stringTerm(s string) (term, error) {
	label, ok := e.strings.labels[s]
	if !ok {
		return term{}, fmt.Errorf("unregistered string constant")
	}
	w := e.strings.width()
	if e.linear {
		return term{strconv.Itoa(label), w}, nil
	}
	return term{fmt.Sprintf("(_ bv%d %d)", label, w), w}, nil
}

func (e *Encoder) stringDomain(s Symbol) string {
	if e.linear {
		return fmt.Sprintf("(assert (and (<= 0 %s) (< %s %d)))\n", s.Name, s.Name, len(e.strings.values))
	}
	return fmt.Sprintf("(assert (bvslt %s (_ bv%d %d)))\n(assert (bvsge %s (_ bv0 %d)))\n", s.Name, len(e.strings.values), s.Bits, s.Name, s.Bits)
}
