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

	"github.com/iishabakaev/goproof/internal/targets"
)

// Strings are only copied and compared for equality. In any execution,
// N input leaves can introduce at most N distinct byte sequences besides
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

func (e *Encoder) collectStrings(ctx context.Context) error {
	t := &e.strings
	t.labels = make(map[string]int)
	for node := range ast.Preorder(e.fn.Decl.Body) {
		if err := ctx.Err(); err != nil {
			return err
		}
		if expr, ok := node.(ast.Expr); ok {
			if v := e.fn.Package.TypesInfo.Types[expr].Value; v != nil && v.Kind() == constant.String {
				t.add(constant.StringVal(v))
			}
		}
	}
	for _, list := range [][]targets.Condition{e.fn.Requires, e.fn.Goals} {
		for _, c := range list {
			if c.Checked == nil {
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
	// Zero initialization is a known value in addition to the N classes
	// introduced by inputs. Its label depends on the literals above.
	t.add("")
	count := len(t.values)
	for _, leaf := range e.fn.Inputs {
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
