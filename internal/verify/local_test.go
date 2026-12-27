package verify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/witness"
)

func TestLocalSliceState(t *testing.T) {
	const src = `package p
const size uint=3
//proof:ensures r==19
//proof:ensures r==16
func Sizes()(r int){x:=make([]int,size);y:=make([]int,1<<4);return len(x)+len(y)}
//proof:ensures ok
//proof:ensures !ok
func Zero()(ok bool){var x=make([]int,0); return x!=nil && len(x)==0}
//proof:requires len(in)==1 && in[0]==4
//proof:ensures x==0 && y==5 && z==7 && other==4 && in[0]==4
//proof:ensures x==z
func Versions(in []int)(x,y,z,other int){
 a:=make([]int,2)
 b:=make([]int,2)
 x=a[0]
 b[0]=in[0]
 a[0]=b[0]+1
 y=a[0]
 a[0]=a[0]+2
 return x,y,a[0]+a[1],b[0]
}
//proof:requires i==0
//proof:ensures x==8 && y==3 && z==9
//proof:ensures x==3
func Simultaneous(i int)(x,y,z int){
 a:=make([]int,3)
 a[0],a[1]=3,8
 i,a[i],a[1]=2,a[1],a[i]
 a[i],a[2]=4,9
 return a[0],a[1],a[i]
}
//proof:ensures x==5 && y==9
func Shadow()(x,y int){
 a:=make([]int,1)
 a[0]=5
 {a:=make([]int,1);a[0]=9;y=a[0]}
 return a[0],y
}
//proof:requires 0<=i && i<10 && 0<=j && j<10
//proof:ensures (i==j && r==v) || (i!=j && r==0)
//proof:ensures r==0
func Indices(i,j,v int)(r int){a:=make([]int,10);a[i]=v; i,v=0,0; return a[j]}
//proof:requires n>=0 && n<=100
//proof:ensures m==n+1 && r==n
func Frozen(n int)(m,r int){if a:=make([]int,n+1); a!=nil{a[n]=n;n=0;return len(a),a[len(a)-1]};return}
//proof:requires n<=100
//proof:ensures (n<=0 && r==0) || (n>0 && ((flag && r==3) || (!flag && r==0)))
//proof:ensures r==0
func Branch(n int,flag bool)(r int){
 if n<=0{return}
 a:=make([]int,n)
 if flag {a[0]=3}
 return a[0]
}
//proof:ensures r
func Guard()(r bool){a:=make([]int,0);return len(a)==0 || a[0]==0}
//proof:requires i==-1
//proof:safe
//proof:ensures true
func Late(i int)(r int){a:=make([]int,1);a[i]=0; if i<0{return};return a[i]}
//proof:safe
func Discard()(r int){a:=make([]int,1);_=a[1];return}
//proof:requires len(s)==0
//proof:ensures true
func RHS(s []int)(r int){a:=make([]int,0);a[0]=s[1];return}
//proof:requires len(s)==0
//proof:safe
func Length(s []int)(r int){_=make([]int,s[0]);return}
//proof:requires p==nil
//proof:safe
func Nil(p *int)(r int){a:=make([]int,1);a[*p]=3;return a[0]}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"Zero", "Sizes", "Versions", "Simultaneous", "Indices", "Branch"} {
			outcomes(t, m[name], Proven, Violated)
		}
		for _, name := range []string{"Frozen", "Guard", "Shadow"} {
			outcomes(t, m[name], Proven)
		}
		w := m["Versions"].Goals[1].Witnesses[0]
		if w.ResultText() != "x=0 y=5 z=7 other=4" || w.Inputs[0].Text() != "slice(len=1){0: 4}" {
			t.Fatal(w)
		}
		outcomes(t, m["Late"], Violated, Violated)
		for _, name := range []string{"Discard", "RHS", "Length", "Nil"} {
			outcomes(t, m[name], Violated)
		}
		for name, want := range map[string]string{"Late": "[i]=0", "RHS": "[1];return", "Length": "[0]);return", "Discard": "[1];return", "Nil": "*p]=3"} {
			for _, g := range m[name].Goals {
				w := g.Witnesses[0]
				if w.Failure == nil || w.Failure.Phase != "body" || !strings.HasPrefix(src[w.Failure.Position.Offset:], want) || w.Path.Return != nil || len(w.Results) > 0 || w.ReturnPos.IsValid() || len(w.Path.Branches) != 0 {
					t.Fatal(name, w)
				}
			}
		}
	})
}

func TestLocalSliceLimit(t *testing.T) {
	const src = `package p
const maxInt = int(^uint(0)>>1)
//proof:requires n<0 && n>=0
//proof:safe
func Impossible(n int)(r int){a:=make([]int,n);for i:=range a {a[i]=i};return len(a)}
//proof:requires n==-1
//proof:safe
//proof:ensures true
func Negative(n int)(r int){_=make([]int,n);return}
//proof:requires n==maxInt
//proof:safe
func Wrap(n int)(r int){a:=make([]int,n+1);return len(a)}
//proof:requires n==maxInt
//proof:safe
func Huge(n int)(r int){a:=make([]int,n);return a[0]}
//proof:requires n>=0
//proof:ensures true
func Open(n int)(r int){a:=make([]int,n);return len(a)}
//proof:requires n==0 || n==maxInt
//proof:safe
func Either(n int)(r int){a:=make([]int,n);return len(a)}
//proof:requires n==maxInt
//proof:ensures r==0
func Dead(n int)(r int){if n<0{_=make([]int,n)};return}
//proof:requires n==268435456
//proof:ensures r==7
func Different(n int)(r int){a:=make([]int,n);a[n-1]=7;return a[n-1]}
//proof:requires n==268435455
//proof:ensures r==n-1
//proof:ensures r==0
func Large(n int)(r int){a:=make([]int,n);for i:=range a{a[i]=i};return a[n-1]}
//proof:requires len(s)==1 || len(s)==maxInt
//proof:safe
func Input(s []int)(r int){a:=make([]int,len(s));return len(a)}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Impossible"], Invalid)
		outcomes(t, m["Negative"], Violated, Violated)
		outcomes(t, m["Wrap"], Violated)
		minInt := int64(math.MinInt64) >> (64 - m["Wrap"].Function.IntBits)
		for name, n := range map[string]int64{"Negative": -1, "Wrap": minInt} {
			for _, g := range m[name].Goals {
				w := g.Witnesses[0]
				if w.Failure == nil || w.Failure.Access.Local != subset.Allocate || w.Failure.Access.Length != n || !strings.HasPrefix(src[w.Failure.Position.Offset:], "make(") || w.ReturnPos.IsValid() || len(w.Results) != 0 {
					t.Fatal(name, w)
				}
			}
		}
		for _, name := range []string{"Huge", "Open", "Either", "Input", "Different"} {
			r := m[name]
			if name == "Different" && r.Function.IntBits == 32 {
				outcomes(t, r, Proven)
				continue
			}
			outcomes(t, r, Unknown)
			var u *subset.Unknown
			if !errors.As(r.Goals[0].Reason, &u) || !strings.Contains(u.Reason, "conservative allocation limit") || !strings.HasPrefix(src[u.Position.Offset:], "make(") {
				t.Fatal(name, r.Goals)
			}
		}
		outcomes(t, m["Dead"], Proven)
		outcomes(t, m["Large"], Proven, Unknown)
		if !errors.Is(m["Large"].Goals[1].Reason, concrete.ErrReplayLimit) {
			t.Fatal(m["Large"].Goals)
		}
	})
}

func TestLocalSliceFill(t *testing.T) {
	const loops = `
//proof:requires 0<=n && n<=1000000
//proof:ensures k<0 || k>=n || r==k
//proof:ensures (0<=k && k<n) || r==-1
func Map(n,k int)(r int){
 a:=make([]int,n)
 for i:=range a {a[i]=i}
 if k<0 || k>=len(a){return -1}
 return a[k]
}
//proof:requires n==0
//proof:safe
func Empty(n int)(r int){a:=make([]int,n);for i:=range a{a[i+1]=i};return len(a)}
//proof:requires n==5
//proof:safe
func Shift(n int)(r int){a:=make([]int,n);for i:=range a{a[i+1]=i};return len(a)}
`
	const src = `package p
const maxInt = int(^uint(0)>>1)
//proof:requires 0<=k && k<n && n<=1000000
//proof:ensures r==n-k-1
//proof:ensures r==n-k
func Reverse(n,k int)(r int){
 out:=make([]int,n)
 for j:=0;j<n;j++ {out[j]=n-j-1}
 n=0
 return out[k]
}
//proof:requires n==2 && k==1 && base==2147483647
//proof:ensures r==base+k
func Width(n,k,base int)(r int){
 a:=make([]int,n)
 for i:=0;i<len(a);i++ {a[i]=base+i}
 base=0
 return a[k]
}
//proof:requires n==2 && k==1 && base==maxInt
//proof:ensures r==base+k
func Wrap(n,k,base int)(r int){
 a:=make([]int,n)
 for i:=range a {a[i]=base+i}
 return a[k]
}
//proof:requires i==20 && n>=2 && n<=1000000
//proof:ensures a==i && b==1 && c==21
func Shadow(n,i int)(a,b,c int){
 x:=make([]int,n)
 x[0]=5
 for i:=range x {x[i]=i}
 b=x[1]
 for j:=0;j<len(x);j++ {x[j]=i+j}
 x[0]=0
 a,i=i,0
 return a,b,x[1]
}
//proof:requires n==1
//proof:safe
func Changed(n int)(r int){a:=make([]int,n);n=0;for i:=0;i<n;i++{a[i]=i};return a[0]}
//proof:requires n==5
//proof:ensures true
func Below(n int)(r int){a:=make([]int,n);for i:=0;i<len(a);i++ {a[i-1]=i};return len(a)}
//proof:requires n==maxInt && i>=0 && i<n
//proof:ensures next==i+1 && next<=n && 0<=n-next && n-next<n-i
func Step(n,i int)(next int){return i+1}
//proof:requires n==maxInt && i==n
//proof:ensures next>i
func PastExit(n,i int)(next int){return i+1}
`
	counted := strings.NewReplacer("func ", "func Count", "i:=range a", "i:=0;i<len(a);i++").Replace(loops)
	callMatrix(t, map[string]string{"p.go": src + loops + counted}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Map"], Proven, Proven)
		outcomes(t, m["CountMap"], Proven, Proven)
		outcomes(t, m["Reverse"], Proven, Violated)
		for _, name := range []string{"Shadow", "Empty", "CountEmpty", "Step"} {
			outcomes(t, m[name], Proven)
		}
		outcomes(t, m["Changed"], Unknown)
		if !strings.Contains(m["Changed"].Goals[0].Reason.Error(), "loop bound") {
			t.Fatal(m["Changed"].Goals)
		}
		for _, name := range []string{"Shift", "CountShift", "Below"} {
			outcomes(t, m[name], Violated)
			w := m[name].Goals[0].Witnesses[0]
			index, step := "5", "4"
			if name == "Below" {
				index, step = "-1", "0"
			}
			if w.Failure == nil || w.Failure.Access.Index != index || w.Failure.Access.Length != 5 || w.Failure.Access.Iteration != step || w.ReturnPos.IsValid() || len(w.Path.Steps) != 2 {
				t.Fatal(w)
			}
		}
		for _, name := range []string{"Width", "Wrap", "PastExit"} {
			r := m[name]
			if name == "Width" && r.Function.IntBits == 64 {
				outcomes(t, r, Proven)
				continue
			}
			outcomes(t, r, Violated)
			w := r.Goals[0].Witnesses[0]
			if got := w.Results[0].Value.Int; got != int64(math.MinInt64)>>(64-r.Function.IntBits) {
				t.Fatal(w)
			}
		}
	})
}

func TestLocalSliceCalls(t *testing.T) {
	const src = `package p
type Record struct{N int; Key string}
//proof:requires limit>=0 && limit<=500
//proof:ensures ok==(x.Key=="ok" && x.N>0 && x.N<=limit)
//proof:ensures !ok || v==x.N
func Parse(x Record,limit int)(v int,ok bool){
 if x.Key!="ok" || x.N<=0 || x.N>limit{return}
 return x.N,true
}
//proof:requires len(in)==1 && limit>=0 && limit<=500
//proof:ensures !found || (0<=k && k<in[0].N && value==limit-k)
//proof:ensures !found
func Pick(in []Record,limit,k int)(value int,found bool){
 n,yes:=Parse(in[0],limit)
 if !yes{return}
 out:=make([]int,n)
 for j:=range out {out[j]=limit-j}
 if k<0 || k>=len(out){return}
 return out[k],true
}
//proof:requires n>0
//proof:ensures r==n
func Id(n int)(r int){return n}
//proof:safe
func After()(r int){a:=make([]int,2);for j:=range a{a[j]=j};return Id(a[1])}
//proof:safe
func Missing()(r int){a:=make([]int,2);for j:=range a{a[j]=j};return Id(a[0])}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Parse"], Proven, Proven)
		outcomes(t, m["Pick"], Proven, Violated)
		w := m["Pick"].Goals[1].Witnesses[0]
		if len(w.Inputs[0].Slice.Elements) != 1 || w.Inputs[0].Slice.Elements[0].Fields[1].Value.Bytes != "ok" || w.Results[0].Value.Int != w.Inputs[1].Value.Int-w.Inputs[2].Value.Int {
			t.Fatal(w)
		}
		outcomes(t, m["After"], Proven)
		outcomes(t, m["Missing"], Unknown)
	})
}

func TestLocalSliceBranches(t *testing.T) {
	const fn = `
//proof:requires k>=0 && k<5
//proof:ensures k!=0 || v==1
//proof:ensures k!=1 || (left && v==2) || (!left && v==0)
//proof:ensures k!=2 || v==3
//proof:ensures k!=3 || v==4
//proof:ensures k!=4 || (right && v==5) || (!right && v==0)
func Place(left,right bool,k int)(v int){
 a:=make([]int,5)
 a[0]=1
 if left{a[1]=2}
 a[2]=3
 a[3]=4
 if right{a[4]=5}
 return a[k]
}
`
	bad := strings.NewReplacer("func Place", "func Swap", "a[4]=5", "a[3]=5;a[4]=4").Replace(fn)
	callMatrix(t, map[string]string{"p.go": "package p\n" + fn + bad}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Place"], Proven, Proven, Proven, Proven, Proven)
		outcomes(t, m["Swap"], Proven, Proven, Proven, Violated, Violated)
		for i, want := range map[int]int64{3: 5, 4: 4} {
			ws := m["Swap"].Goals[i].Witnesses
			if len(ws) != 2 || ws[0].Inputs[0].Value == ws[1].Inputs[0].Value {
				t.Fatal(ws)
			}
			for _, w := range ws {
				if !w.Inputs[1].Value.Bool || w.Inputs[2].Value.Int != int64(i) || w.Results[0].Value.Int != want || len(w.Path.Branches) != 2 || !w.Path.Branches[1].Taken {
					t.Fatal(w)
				}
			}
		}
	})
}

func TestLocalSliceReplay(t *testing.T) {
	requireZ3(t)
	const body = `package p
//proof:requires n==5
//proof:ensures r==0
func F(n int)(r int){
 a:=make([]int,n)
 a[0]=4
 for j:=0;j<len(a);j++ {a[%s]=j+1}
 return a[0]
}`
	for _, index := range []string{"j", "j+1"} {
		f := load(t, "386", fmt.Sprintf(body, index))
		var c *witness.Candidate
		result := proof.Check(t.Context(), f, standalone, func(p proof.Pair) { c = p.Candidate })
		if result.Status != proof.Complete || c == nil || len(c.Reads) != map[string]int{"j": 4, "j+1": 3}[index] || len(c.Elements) != 0 || c.Reads[2].Iteration != "4" || c.Reads[2].Value != 5 {
			t.Fatal(result, c)
		}
		v := witness.Check(t.Context(), f, *c, witness.Exact)
		if v.Status != witness.Violated || (v.Witness.Failure == nil) != (index == "j") {
			t.Fatal(v)
		}
		for name, change := range map[string]func(*witness.Candidate){
			"source":   func(x *witness.Candidate) { x.Reads[0].Source++ },
			"make":     func(x *witness.Candidate) { x.Reads[0].Length++ },
			"write":    func(x *witness.Candidate) { x.Reads[1].Value++ },
			"order":    func(x *witness.Candidate) { x.Reads[0], x.Reads[1] = x.Reads[1], x.Reads[0] },
			"index":    func(x *witness.Candidate) { x.Reads[2].Index = "2" },
			"step":     func(x *witness.Candidate) { x.Reads[2].Iteration = "3" },
			"length":   func(x *witness.Candidate) { x.Reads[2].Length = 6 },
			"position": func(x *witness.Candidate) { x.Reads[2].Pos++ },
			"last":     func(x *witness.Candidate) { x.Reads[len(x.Reads)-1].Value++ },
			"sparse": func(x *witness.Candidate) {
				x.Elements = map[concrete.Element][]concrete.Value{{Source: x.Reads[0].Source, Index: 0}: {concrete.Integer(1)}}
			},
			"result": func(x *witness.Candidate) { x.Results = []concrete.Value{concrete.Integer(9)} },
		} {
			t.Run(index+"/"+name, func(t *testing.T) {
				x := *c
				x.Reads = slices.Clone(c.Reads)
				change(&x)
				for model, want := range map[witness.Model]witness.Status{witness.Exact: witness.Error, witness.Approximate: witness.Unknown} {
					if got := witness.Check(t.Context(), f, x, model); got.Status != want || got.Witness != nil {
						t.Fatal(got)
					}
				}
			})
		}
		for _, kind := range []proof.Kind{proof.Coverage, proof.Safety, proof.LocalLimit} {
			if kind == proof.LocalLimit && index != "j" {
				continue
			}
			r := Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
				a, err := standalone(ctx, q)
				if q.Kind == kind {
					a.Status, a.Reason = solver.Unknown, "budget"
				}
				return a, err
			})
			outcomes(t, r, Unknown)
		}
		r := Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			a, err := standalone(ctx, q)
			if a.Status == solver.Sat {
				for _, v := range q.Variables {
					if strings.HasSuffix(v.Name, "step") {
						a.Values[v.Name] = solver.Value{Int: big.NewInt(3)}
					}
				}
			}
			return a, err
		})
		outcomes(t, r, Error)
		if len(r.Errors) != 1 || !strings.Contains(r.Errors[0].Error(), "claimed reads") {
			t.Fatal(r.Errors)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		outcomes(t, Check(ctx, f, time.Minute, standalone), Unknown)
		outcomes(t, Check(t.Context(), f, 0, nil), Unknown)
	}
}

func TestLocalSliceAccessBudget(t *testing.T) {
	requireZ3(t)
	src := "package p\n//proof:safe\nfunc F()(r int){a:=make([]int,1);" + strings.Repeat("a[0]=1;", 1024) + "return a[0]}"
	f := load(t, "386", src)
	r := Check(t.Context(), f, time.Minute, nil)
	outcomes(t, r, Unknown)
	if !strings.Contains(r.StopReason.Error(), "read expansion limit") {
		t.Fatal(r.StopReason)
	}
}
