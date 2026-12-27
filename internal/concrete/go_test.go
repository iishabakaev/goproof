package concrete

import (
	"fmt"
	"go/ast"
	"math"
	"math/big"
	"os"
	"slices"
	"strings"
	"testing"
)

// Run compiled, trusted Go code on the host. The interpreter gets the same
// operations on int, type-checked for the corresponding Linux target.
func TestGoWidths(t *testing.T) {
	t.Run("386", func(t *testing.T) { compareGo[int32](t, "386", math.MaxInt32) })
	t.Run("amd64", func(t *testing.T) { compareGo[int64](t, "amd64", math.MaxInt64) })
}

func compareGo[I int32 | int64](t *testing.T, arch string, maxInt I) {
	minInt := -maxInt - 1
	edges := []I{minInt, minInt + 1, -1, 0, 1, maxInt - 1, maxInt}
	// Supplement the edge cases with exact fits, rejection, a zero request
	// and the same 32-bit overflow probe on amd64.
	inputs := [][3]I{{8, 10, 2}, {8, 10, 5}, {8, 10, 0}, {1, 2, 1}}
	if maxInt > math.MaxInt32 {
		inputs = append(inputs, [3]I{math.MaxInt32, math.MaxInt32, 1})
	}
	for _, u := range edges {
		for _, l := range edges {
			for _, a := range edges {
				inputs = append(inputs, [3]I{u, l, a})
			}
		}
	}

	data, err := os.ReadFile("../../examples/allocate/allocate.go")
	if err != nil {
		t.Fatal(err)
	}
	src := strings.TrimPrefix(string(data), "package allocate")
	for _, tc := range []struct {
		name, from, to string
		call           func(u, l, a I) (I, bool)
	}{
		{"A", "", "", func(u, l, a I) (I, bool) {
			if a > l-u {
				return u, true
			}
			return u + a, false
		}},
		{"B", "return used + amount", "return used", func(u, l, a I) (I, bool) {
			if a > l-u {
				return u, true
			}
			return u, false
		}},
		{"C", "return used\n", "return used + amount\n", func(u, l, a I) (I, bool) {
			if a > l-u {
				return u + a, true
			}
			return u + a, false
		}},
		{"D", "amount > limit-used {", "used+amount > limit {", func(u, l, a I) (I, bool) {
			if u+a > l {
				return u, true
			}
			return u + a, false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := load(t, arch, strings.Replace(src, tc.from, tc.to, 1))
			branch := f.Decl.Body.List[0].(*ast.IfStmt)
			for _, in := range inputs {
				u, l, a := in[0], in[1], in[2]
				want, taken := tc.call(u, l, a)
				ret := f.Decl.Body.List[1]
				if taken {
					ret = branch.Body.List[0]
				}
				// Contracts stay exact even for inputs outside P.
				sum := new(big.Int).Add(big.NewInt(int64(u)), big.NewInt(int64(a)))
				fits := sum.Cmp(big.NewInt(int64(l))) <= 0
				req := []bool{u >= 0, l >= u, a >= 0}
				goals := []bool{want <= l, want >= u, !fits || sum.Cmp(big.NewInt(int64(want))) == 0, fits || want == u}
				got := run(t, f, Integer(int64(u)), Integer(int64(l)), Integer(int64(a)))
				if got.Results[0] != Integer(int64(want)) || got.Return != ret || !slices.Equal(got.Path, []Branch{{branch, taken}}) ||
					!slices.Equal(got.Requires, req) || !slices.Equal(got.Ensures, goals) {
					t.Fatalf("w=%d Allocate%v: want %d branch=%t return=%v requires=%v ensures=%v, got %+v", f.IntBits, in, want, taken, ret, req, goals, got)
				}
			}
			t.Logf("w=%d Allocate: %d calls", f.IntBits, len(inputs))
		})
	}

	for _, tc := range []struct {
		name, src string
		call      func(I) I
	}{
		{"E", fmt.Sprintf(`//proof:requires x == %d
//proof:ensures r <= x
//proof:ensures r == x + 1
func Inc(x int) (r int) { return x + 1 }`, maxInt), func(x I) I { return x + 1 }},
		{"F", `//proof:ensures r == x + 1
func Inc(x int) (r int) { return x + 1 }`, func(x I) I { return x + 1 }},
		{"Dec", `//proof:ensures r == x - 1
func Dec(x int) (r int) { return x - 1 }`, func(x I) I { return x - 1 }},
		{"Neg", `//proof:ensures r == -x
func Neg(x int) (r int) { return -x }`, func(x I) I { return -x }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := load(t, arch, tc.src)
			for _, x := range edges {
				want := tc.call(x)
				req := []bool{}
				goals := []bool{x != maxInt}
				switch tc.name {
				case "E":
					req = []bool{x == maxInt}
					goals = []bool{want <= x, x != maxInt}
				case "Dec", "Neg":
					goals = []bool{x != minInt}
				}
				got := run(t, f, Integer(int64(x)))
				if got.Results[0] != Integer(int64(want)) || !slices.Equal(got.Requires, req) || !slices.Equal(got.Ensures, goals) {
					t.Fatalf("w=%d %s(%d): want %d requires=%v ensures=%v, got %+v", f.IntBits, f.Decl.Name, x, want, req, goals, got)
				}
			}
			t.Logf("w=%d %s: %d calls", f.IntBits, f.Decl.Name, len(edges))
		})
	}
}

func TestGoAssignments(t *testing.T) {
	t.Run("386", func(t *testing.T) { compareAssignments[int32](t, "386", math.MaxInt32) })
	t.Run("amd64", func(t *testing.T) { compareAssignments[int64](t, "amd64", math.MaxInt64) })
}

func compareAssignments[I int32 | int64](t *testing.T, arch string, max I) {
	f := load(t, arch, `type Pair struct{X,Y int}
//proof:ensures r.Y == p.X
//proof:ensures r.X == p.Y + 1
func F(p Pair)(r Pair,flag bool){
 var (q = p; y = q.Y+1)
 p,p.Y=Pair{X:y},q.X
 if n:=p.X+p.Y;n<0 {r,flag=p,true} else {r.X,r.Y=y,q.X}
 return
}`)
	type pair struct{ X, Y I }
	trusted := func(p pair) (r pair, flag bool) {
		var (
			q = p
			y = q.Y + 1
		)
		p, p.Y = pair{X: y}, q.X
		if n := p.X + p.Y; n < 0 {
			r, flag = p, true
		} else {
			r.X, r.Y = y, q.X
		}
		return
	}
	edges := []I{-max - 1, -1, 0, 1, max}
	for _, x := range edges {
		for _, y := range edges {
			r, flag := trusted(pair{x, y})
			got := run(t, f, Integer(int64(x)), Integer(int64(y)))
			want := []Value{Integer(int64(r.X)), Integer(int64(r.Y)), Boolean(flag)}
			if !slices.Equal(got.Results, want) || len(got.Path) != 1 || got.Path[0].Taken != flag || !slices.Equal(got.Ensures, []bool{true, y != max}) {
				t.Fatalf("%v,%v: %+v want %v", x, y, got, want)
			}
		}
	}
}
