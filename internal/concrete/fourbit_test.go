package concrete

import (
	"go/ast"
	"go/types"
	"math/big"
	"slices"
	"testing"

	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/testdata/fourbit"
)

func TestFourBit(t *testing.T) {
	value := func(x any) Value {
		if b, ok := x.(bool); ok {
			return Boolean(b)
		}
		return Integer(int64(x.(int)))
	}
	for _, ex := range fourbit.Examples(t) {
		t.Run(ex.Name, func(t *testing.T) {
			f := load(t, "386", ex.Source)
			branch := f.Decl.Body.List[0].(*ast.IfStmt)
			expressions := fourbit.Expressions(f)
			for _, row := range ex.Rows {
				var in []Value
				for _, x := range row.Inputs {
					in = append(in, value(x))
				}
				ret := f.Decl.Body.List[1]
				if row.Taken {
					ret = branch.Body.List[0]
				}
				got, err := evaluate(t.Context(), f, in, 4)
				if err != nil || got.Results[0] != value(row.Result) || got.Return != ret || !slices.Equal(got.Path, []Branch{{branch, row.Taken}}) ||
					!slices.Equal(got.Requires, row.Requires) || !slices.Equal(got.Ensures, row.Goals) {
					t.Fatalf("w=4 %s%v: want %v branch=%t return=%v requires=%v ensures=%v, got %+v (%v)", ex.Name, row.Inputs, row.Result, row.Taken, ret, row.Requires, row.Goals, got, err)
				}
				vars := map[subset.Place]operand{{Root: f.Signature.Results().At(0)}: asOperand(got.Results[0])}
				for i, v := range in {
					vars[f.Inputs[i].Place] = asOperand(v)
				}
				for _, x := range expressions {
					e := evaluator{ctx: t.Context(), vars: vars}
					if x.Condition != nil {
						e.uses = x.Condition.Uses
					} else {
						e.bits, e.info, e.uses = 4, f.Package.TypesInfo, f.Package.TypesInfo.Uses
					}
					v, err := e.expr(x.Node)
					if err != nil || !fourbit.Equal(row.Want(x), v.n, v.b) {
						var actual any = v.b
						if v.n != nil {
							actual = v.n
						}
						t.Fatalf("w=4 %s%v %s: want %v, got %v (%v)", ex.Name, row.Inputs, x, row.Want(x), actual, err)
					}
				}
			}
			t.Logf("w=4 %s: %d inputs", ex.Name, len(ex.Rows))
		})
	}
}

func asOperand(v Value) operand {
	if v.Kind == types.Int {
		return operand{kind: types.Int, n: big.NewInt(v.Int)}
	}
	return boolean(v.Bool)
}
