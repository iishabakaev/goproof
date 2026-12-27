package verify

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/witness"
)

func TestReadPaths(t *testing.T) {
	const src = `package p
type Empty struct{}
type Profile struct{ N int; Empty Empty; Values []int }
type Audio struct{ Profile *Profile }
type Request struct{ Audio *Audio }
//proof:ensures r == (p.Audio!=nil && p.Audio.Profile!=nil && p.Audio.Profile.N>0)
func Present(p Request)(r bool){
 if p.Audio==nil||p.Audio.Profile==nil{return false}
 return p.Audio.Profile.N>0
}
//proof:requires p.Audio==nil
//proof:safe
func First(p Request)(r bool){return p.Audio.Profile!=nil}
//proof:requires p.Audio!=nil && p.Audio.Profile==nil
//proof:safe
func Second(p Request)(r bool){return p.Audio.Profile.N>0}
//proof:safe
func EmptyField(p *Profile)(r Empty){return p.Empty}
//proof:safe
func EmptyPointer(p *Empty)(r Empty){return *p}
//proof:safe
func EmptyElement(s []Empty)(r Empty){return s[0]}
//proof:safe
func Explicit(p *Profile)(r int){return (*p).N}
//proof:ensures r == (nil!=p && (*p).N==len(p.Values))
func Guard(p *Profile)(r bool){return p!=nil && p.N==len((*p).Values)}
//proof:ensures r == (nil==p || *p>0)
func Either(p *int)(r bool){return p==nil || *p>0}
//proof:ensures true
func Len(p *Profile)(r int){return len(p.Values)}
//proof:requires i>=0 && i<len(s)
//proof:safe
//proof:ensures r==s[i]
func At(s []int,i int)(r int){return s[i]}
//proof:requires i==-1 && len(s)==1
//proof:safe
func Low(s []int,i int)(r int){if i<len(s){return s[i]};return}
//proof:requires len(s)==1 && i==len(s)
//proof:safe
func High(s []int,i int)(r int){if i>=0{return s[i]};return}
//proof:requires nil!=s && len(s)==0
//proof:safe
//proof:ensures true
func EmptySlice(s []int)(r int){return s[0]}
//proof:requires s==nil && len(s)>0
//proof:safe
func Impossible(s []int)(r int){return len(s)}
//proof:ensures r == (len(s)==0 || s[0]>0)
func Early(s []int)(r bool){if len(s)<1{return true};return s[0]>0}
//proof:safe
func Test(s []int)(r int){if s[0]>0{return 1};return}
//proof:safe
func Init(s []int)(r int){if x:=s[0];len(s)>0{return x};return}
//proof:safe
func Local(s []int)(r int){var x=s[0];if len(s)<1{return};return x}
//proof:safe
func Discard(s []int)(r int){_,r=s[0],1;return}
//proof:requires len(s)==0
//proof:ensures true
func Before(s []int)(r int){r=s[0];if len(s)==0{return 0};return}
//proof:requires len(s)==0
//proof:safe
//proof:ensures s[0]==r
//proof:ensures r==3
//proof:ensures r!=3
func After(s []int)(r int){return 3}
//proof:requires s==nil
//proof:ensures r
func Skipped(s []int)(r bool){return len(s)>0 && s[0]>0}
//proof:ensures r==0 && p==nil && s==nil && len(s)==0
func Zero()(p *int,s []int,r int){return}
//proof:ensures q==nil && len(t)==0
func Reset(p *int,s []int)(q *int,t []int){p,s=nil,nil;return p,s}
type Number int
type Ptr *Number
type Bits []bool
//proof:requires p!=nil && *p!=nil && v!=nil && len(*v)>0
//proof:ensures r==**p && b==(*v)[0]
func Nested(p *Ptr,v *Bits)(r Number,b bool){q:=*p;t:=*v;p,v=nil,nil;return *q,t[0]}
//proof:requires len(s)>0 && s[0]=="\xff"
//proof:ensures r=="\xff" && t[0]==s[0]
func Bytes(s []string)(t []string,r string){t=s;r=t[0];return}
//proof:requires p!=nil && p.Profile!=nil
//proof:ensures r==p.Profile.N && q.Profile==nil
func CopyField(p *Audio)(q Audio,r int){q=*p;q.Profile=nil;return q,p.Profile.N}
//proof:requires p!=nil && p.Profile!=nil && len(p.Profile.Values)>0
//proof:ensures s!=nil && s[0]==p.Profile.Values[0]
//proof:ensures false
func Project(p *Audio)(s []int){return p.Profile.Values}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"Present", "Guard", "Either", "Early", "Zero", "Reset", "Nested", "Bytes", "CopyField"} {
			outcomes(t, m[name], Proven)
		}
		outcomes(t, m["Project"], Proven, Violated)
		project := m["Project"].Goals[1].Witnesses[0]
		if project.Results[0].Slice == nil || len(project.Results[0].Slice.Elements) != 0 {
			t.Fatal("an unrelated postcondition must not add observations", project)
		}
		outcomes(t, m["At"], Proven, Proven)
		outcomes(t, m["Impossible"], Invalid)
		for _, name := range []string{"First", "Second", "EmptyField", "EmptyPointer", "Explicit", "Len", "Low", "High", "Test", "Init", "Local", "Discard", "Before", "EmptyElement"} {
			r := m[name]
			outcomes(t, r, Violated)
			if name == "Test" && len(r.Goals[0].Witnesses) != 1 {
				t.Fatal("duplicate failing prefix", r.Goals)
			}
			for _, w := range r.Goals[0].Witnesses {
				if w.Failure == nil || w.Failure.Phase != "body" || w.ReturnPos.IsValid() || len(w.Results) != 0 || w.Path.Return != nil {
					t.Fatal(name, w)
				}
				a := w.Failure.Access
				if !a.Failed || !a.Pos.IsValid() {
					t.Fatal(name, a)
				}
				switch name {
				case "Low", "High":
					if a.Length != 1 || a.Index != map[string]string{"Low": "-1", "High": "1"}[name] || len(w.Path.Branches) != 1 || !w.Path.Branches[0].Taken {
						t.Fatal(name, w)
					}
				case "Test", "Init", "Local", "Discard", "Before", "EmptyElement":
					if a.Length != 0 || a.Index != "0" || len(w.Path.Branches) != 0 {
						t.Fatal(name, w)
					}
				default:
					if a.Index != "" || a.Source != 0 {
						t.Fatal(name, w)
					}
					suffix := map[string]string{"First": "Profile!", "Second": "N>", "Explicit": "*p)", "EmptyField": "Empty}", "EmptyPointer": "*p}", "Len": "Values)"}[name]
					if !strings.HasPrefix(src[w.Failure.Position.Offset:], suffix) {
						t.Fatal(name, w.Failure)
					}
				}
			}
		}
		outcomes(t, m["EmptySlice"], Violated, Violated)
		for _, g := range m["EmptySlice"].Goals {
			w := g.Witnesses[0]
			if s := w.Inputs[0].Slice; s == nil || s.Length != 0 || len(s.Elements) != 0 || w.Failure.Access.Source == 0 {
				t.Fatal(w)
			}
		}
		outcomes(t, m["After"], Proven, Violated, Proven, Violated)
		w := m["After"].Goals[1].Witnesses[0]
		if w.Failure == nil || w.Failure.Phase != "ensures" || w.Failure.Position.Line != w.ConditionPos.Line || w.Failure.Position.Column != len("//proof:ensures s")+1 || w.ReturnPos.Line != w.ConditionPos.Line+3 || w.Results[0].Value != concrete.Integer(3) {
			t.Fatal(w)
		}
		if m["After"].Goals[3].Witnesses[0].Failure != nil {
			t.Fatal("unrelated goal failure")
		}
		outcomes(t, m["Skipped"], Violated)
		w = m["Skipped"].Goals[0].Witnesses[0]
		if w.Failure != nil || w.Inputs[0].Text() != "nil" || w.Results[0].Value != concrete.Boolean(false) {
			t.Fatal(w)
		}
	})
}

func TestReadRequires(t *testing.T) {
	const src = `package p
//proof:requires len(s)>0
//proof:requires s[0]>0
//proof:ensures r>0
func A(s []int)(r int){return s[0]}
//proof:requires s[0]>0
//proof:requires len(s)>0
//proof:ensures r>0
func B(s []int)(r int){return s[0]}
//proof:requires len(s)>0 && s[0]>0
//proof:ensures r>0
func C(s []int)(r int){return s[0]}
//proof:requires s[0]>0 && len(s)>0
//proof:safe
func D(s []int)(r int){return 0}
//proof:requires s[0]>0
//proof:safe
func E(s []int)(r int){return s[0]}
//proof:requires s[0]>0
//proof:requires s[0]<=0
//proof:safe
func Both(s []int)(r int){return 0}
//proof:requires *p>0
//proof:requires nil!=p
//proof:safe
func P(p *int)(r int){return *p}
//proof:requires nil==p || *p==7
//proof:ensures p==nil || r==7
func Q(p *int)(r int){if p==nil{return};return *p}
//proof:requires *p>0
//proof:safe
func R(p *int)(r int){return}
//proof:requires len(s)==1
//proof:requires s[0]>0 && s[1]>0
//proof:requires s[0]<0
//proof:safe
func False(s []int)(r int){return}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"A", "B", "C", "P", "Q"} {
			outcomes(t, m[name], Proven)
		}
		for _, name := range []string{"D", "E", "Both", "R", "False"} {
			r := m[name]
			outcomes(t, r, Invalid)
			var u *witness.Undefined
			if name == "False" {
				if r.StopReason.Error() != "unsatisfiable preconditions" {
					t.Fatal(r.StopReason)
				}
				continue
			}
			if !errors.As(r.StopReason, &u) || u.Position.Line != r.Function.Requires[0].Position.Line || u.Position.Column != map[bool]int{true: 18, false: 19}[name == "R"] || len(u.Inputs) != 1 {
				t.Fatal(name, r.StopReason)
			}
		}
	})
}

func TestReadOverflow(t *testing.T) {
	requireZ3(t)
	for arch, max := range map[string]string{"386": "2147483647", "amd64": "9223372036854775807"} {
		for _, input := range []string{"2147483647", max} {
			src := `package p
//proof:requires i==` + input + ` && len(s)==1
//proof:safe
//proof:ensures !(i>=0 && i+1<len(s) && s[i+1]!=0)
func F(s []int,i int)(r bool){return i>=0 && i+1<len(s) && s[i+1]!=0}`
			for _, solve := range []proof.Solve{nil, standalone} {
				verify := func(src string) Result { return Check(t.Context(), load(t, arch, src), 10*time.Second, solve) }
				r := verify(src)
				if input == max {
					outcomes(t, r, Violated, Violated)
					a := r.Goals[0].Witnesses[0].Failure.Access
					if a.Index != map[string]string{"386": "-2147483648", "amd64": "-9223372036854775808"}[arch] || a.Length != 1 {
						t.Fatal(a)
					}
				} else {
					outcomes(t, r, Proven, Proven)
				}
				guarded := strings.Replace(src, "return i>=0", "return i+1>=0 && i>=0", 1)
				outcomes(t, verify(guarded), Proven, Proven)
				exact := verify(strings.Replace(guarded, "!(i>=0 && i+1<len(s) && s[i+1]!=0)", "s[i+1]==0", 1))
				outcomes(t, exact, Proven, Violated)
				w := exact.Goals[1].Witnesses[0]
				n, _ := new(big.Int).SetString(input, 10)
				if w.Failure.Access.Index != n.Add(n, big.NewInt(1)).String() || w.Failure.Phase != "ensures" || w.Results[0].Value != concrete.Boolean(false) {
					t.Fatal(w)
				}
			}
			if arch == "386" {
				break
			}
		}
	}
}

func TestReadSourcesAndCalls(t *testing.T) {
	const src = `package p
type Row struct{Code string; N int}
type List []Row
type Box struct{Items List; P *int}
//proof:requires len(s)>0
//proof:ensures r==s[0]
func Head(s []int)(r int){return s[0]}
//proof:requires len(s)>0
//proof:requires s[0]>0
//proof:ensures r>0
func Positive(s []int)(r int){if s[0]==1{return 1};return s[0]}
//proof:ensures r==x
func Id(x int)(r int){return x}
//proof:ensures r==(len(s)>0 && s[0]>0)
func Guarded(s []int)(r bool){return len(s)>0 && Head(s)>0 && Positive(s)>0}
//proof:safe
func Unguarded(s []int)(r int){return Head(s)}
//proof:requires len(s)>0
//proof:safe
func Missing(s []int)(r int){return Positive(s)}
//proof:requires len(s)==0
//proof:safe
func Arg(s []int)(r int){return Id(s[0])}
//proof:requires len(s)==0
//proof:safe
func Before(s []int)(r bool){return s[0]>0 && Head(s)>0}
//proof:requires len(s)==2 && s[0]==3
//proof:ensures r==s[0]
//proof:ensures r==s[1]
func Compound(s []int)(r int){t:=s;return Positive(t)}
//proof:requires i>=0 && i<len(a) && j>=0 && j<len(b)
//proof:ensures r==(a[i].Code==b[j].Code)
func Compare(a,b List,i,j int)(r bool){return a[i].Code==b[j].Code}
//proof:requires i>=0 && i<len(b.Items) && j>=0 && j<len(b.Items) && i==j
//proof:ensures ok && r==b.Items[j].N
func Copy(b Box,i,j int)(r int,ok bool){
 t:=b
 b.Items=nil
 row:=t.Items[i]
 i=i+1
 return row.N,Compare(t.Items,t.Items,i-1,j)
}
//proof:requires len(s)==2 && i==0 && j==1
//proof:ensures r==s[j].N
func Different(s List,i,j int)(r int){t:=s;return t[i].N}
//proof:requires len(a)>0 && len(b)>0
//proof:ensures r==b[0] && l==a[0]
//proof:ensures r==l
//proof:ensures r!=l
func Rebind(a,b []int)(l,r int){t:=a;l=t[0];t=b;return l,t[0]}
//proof:requires b.P!=nil && p!=nil
//proof:ensures *b.P==l && r==*p
//proof:ensures r==l
func Pointers(b Box,p *int)(l,r int){t:=b;t.P=p;return *b.P,*t.P}
//proof:ensures (flag && len(r)==len(a)) || (!flag && len(r)==len(b))
func Choose(a,b []int,flag bool)(r []int){if flag{return a};return b}
//proof:requires len(a)>0 && len(b)>0
//proof:ensures (flag && r==a[0]) || (!flag && r==b[0])
//proof:ensures r==a[0]
func Branch(a,b []int,flag bool)(r int){return Head(Choose(a,b,flag))}
//proof:requires len(s)>0 && s[0]==7
//proof:ensures r==7
func Through(s []int)(r int){n:=Head(s);if n!=7{return};return Positive(s)}
//proof:requires len(s)>0
//proof:ensures r==s[0]
func Conditional(s []int)(r int){if s[0]>0{return s[0]};return Head(s)}
//proof:requires len(s)>0 && s[0]>0
//proof:ensures r==0
func Replay(s []int)(r int){return Conditional(s)}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"Head", "Positive", "Id", "Guarded", "Compare", "Copy", "Choose", "Through", "Conditional"} {
			outcomes(t, m[name], Proven)
		}
		for _, name := range []string{"Unguarded", "Missing"} {
			r := m[name]
			outcomes(t, r, Unknown)
			var call *targets.CallError
			callee := map[string]string{"Unguarded": "Head", "Missing": "Positive"}[name]
			require := m[callee].Function.Requires[map[string]int{"Missing": 1}[name]]
			want := "call " + callee + ": requires " + require.Directive.Expr + " at " + require.Position.String() + " not proven"
			if !errors.As(r.StopReason, &call) || call.Position.Line != r.Function.Goals[0].Position.Line+1 || !strings.HasPrefix(src[call.Position.Offset:], callee+"(") || call.Message != want {
				t.Fatal(name, r.StopReason)
			}
		}
		for _, name := range []string{"Arg", "Before"} {
			outcomes(t, m[name], Violated)
			w := m[name].Goals[0].Witnesses[0]
			if w.Failure.Access.Index != "0" || w.Failure.Phase != "body" {
				t.Fatal(w)
			}
		}
		outcomes(t, m["Replay"], Violated)
		outcomes(t, m["Rebind"], Proven, Violated, Violated)
		for _, name := range []string{"Compound", "Pointers", "Branch"} {
			outcomes(t, m[name], Proven, Violated)
		}
		outcomes(t, m["Different"], Violated)
		w := m["Different"].Goals[0].Witnesses[0]
		s := w.Inputs[0].Slice
		if len(s.Elements) != 2 || s.Elements[0].Name != "0" || s.Elements[1].Name != "1" || s.Elements[0].Fields[1].Value == s.Elements[1].Fields[1].Value || w.Results[0].Value != s.Elements[0].Fields[1].Value {
			t.Fatal(w)
		}
	})
}

func TestReadStringClasses(t *testing.T) {
	// Neither the two elements nor the independent parameter may use
	// a constant label. The two calls read different cells of the same input.
	const src = `package p
type Key string
type Row struct{Codec Key}
//proof:requires 0<=i && i<len(s)
//proof:ensures r==s[i].Codec
func Get(s []Row,i int)(r Key){return s[i].Codec}
//proof:requires len(s)==2 && p.Codec!=""
 //proof:ensures r == (s[0].Codec!=s[1].Codec)
 //proof:ensures !r || s[0].Codec=="" || s[1].Codec=="" || s[0].Codec==p.Codec || s[1].Codec==p.Codec
func Distinct(s []Row,p Row)(r bool){return Get(s,0)!=Get(s,1)}
//proof:requires len(s)==2 && p.Codec!=""
 //proof:ensures !r
func Hidden(s []Row,p Row)(r bool){
 a,b:=Get(s,0),Get(s,1)
 return a!="" && b!="" && a!=b && a!=p.Codec && b!=p.Codec
}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		outcomes(t, m["Get"], Proven)
		outcomes(t, m["Distinct"], Proven, Violated)
		outcomes(t, m["Hidden"], Violated)
		for _, g := range []Goal{m["Distinct"].Goals[1], m["Hidden"].Goals[0]} {
			w := g.Witnesses[0]
			elems := w.Inputs[0].Slice.Elements
			a, b, p := elems[0].Fields[0].Value.Bytes, elems[1].Fields[0].Value.Bytes, w.Inputs[1].Fields[0].Value.Bytes
			if a == "" || b == "" || p == "" || a == b || b == p || a == p || w.Results[0].Value != concrete.Boolean(true) {
				t.Fatal(w)
			}
		}
	})
}

func TestReadReplay(t *testing.T) {
	requireZ3(t)
	f := load(t, "386", `package p
//proof:requires p!=nil && *p==3 && len(s)==1 && s[0]==4
//proof:safe
func F(p *int,s []int)(r int){if *p>s[0]{return 0};return s[1]}`)
	var c *witness.Candidate
	result := proof.Check(t.Context(), f, standalone, func(p proof.Pair) {
		if p.Candidate != nil {
			c = p.Candidate
		}
	})
	if result.Status != proof.Complete || c == nil || len(c.Reads) != 5 || len(c.Path.Branches) != 1 || c.Path.Return != nil || len(c.Results) != 0 {
		t.Fatal(result, c)
	}
	for _, model := range []witness.Model{witness.Exact, witness.Approximate} {
		if v := witness.Check(t.Context(), f, *c, model); v.Status != witness.Violated || v.Witness.Failure.Access.Index != "1" {
			t.Fatal(v)
		}
	}
	for name, change := range map[string]func(*witness.Candidate){
		"index":    func(c *witness.Candidate) { c.Reads[4].Index = "2" },
		"length":   func(c *witness.Candidate) { c.Reads[4].Length = 2 },
		"position": func(c *witness.Candidate) { c.Reads[4].Pos++ },
		"nil":      func(c *witness.Candidate) { c.Inputs[0] = concrete.Reference(0) },
		"source":   func(c *witness.Candidate) { c.Reads[2].Source++ },
		"branch":   func(c *witness.Candidate) { c.Path.Branches[0].Taken = true },
		"path":     func(c *witness.Candidate) { c.Path.Steps = []ast.Stmt{} },
		"return":   func(c *witness.Candidate) { c.Path.Return = f.Decl.Body.List[1].(*ast.ReturnStmt) },
		"fault":    func(c *witness.Candidate) { c.Reads[4].Failed = false },
		"sparse":   func(c *witness.Candidate) { c.Elements = nil },
		"missing":  func(c *witness.Candidate) { c.Reads = c.Reads[:4] },
	} {
		t.Run(name, func(t *testing.T) {
			x := *c
			x.Inputs = slices.Clone(c.Inputs)
			x.Reads = slices.Clone(c.Reads)
			x.Path.Branches = slices.Clone(c.Path.Branches)
			change(&x)
			for model, want := range map[witness.Model]witness.Status{witness.Exact: witness.Error, witness.Approximate: witness.Unknown} {
				if v := witness.Check(t.Context(), f, x, model); v.Status != want || v.Witness != nil {
					t.Fatal(name, v)
				}
			}
		})
	}
	for _, kind := range []proof.Kind{proof.Defined, proof.Coverage, proof.Safety} {
		r := Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			a, err := standalone(ctx, q)
			if q.Kind == kind {
				a.Status, a.Reason = solver.Unknown, "budget"
			}
			return a, err
		})
		outcomes(t, r, Unknown)
	}
	for _, kind := range []proof.Kind{proof.Coverage, proof.Safety} {
		r := Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
			a, err := standalone(ctx, q)
			if q.Kind == kind {
				if kind == proof.Coverage {
					a.Status = solver.Sat
				} else if a.Status == solver.Sat {
					for _, v := range q.Variables {
						if strings.HasPrefix(v.Name, "out") {
							t.Fatal("bound a return before a panic")
						}
						if strings.HasSuffix(v.Name, "index") {
							a.Values[v.Name] = solver.Value{Int: big.NewInt(9)}
						}
					}
				}
			}
			return a, err
		})
		if len(r.Errors) == 0 || r.Goals[0].Status != Error || len(r.Goals[0].Witnesses) != 0 {
			t.Fatal(r)
		}
	}
}

func TestReadProofStages(t *testing.T) {
	requireZ3(t)
	const src = `package p
//proof:requires s[0]>0
//proof:safe
func F(s []int)(r int){return s[0]}`
	f := load(t, "amd64", src)
	r := Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		if q.Kind != proof.Defined {
			t.Fatal(q.Kind)
		}
		a, err := standalone(ctx, q)
		for _, v := range q.Variables {
			if strings.HasPrefix(v.Name, "out") {
				t.Fatal("requires bound a future result")
			}
			if strings.HasSuffix(v.Name, "index") {
				a.Values[v.Name] = solver.Value{Int: big.NewInt(1)}
			}
		}
		return a, err
	})
	if len(r.Errors) == 0 || r.Goals[0].Status != Error || !strings.Contains(r.Errors[0].Error(), "claimed reads") {
		t.Fatal(r)
	}
	f = load(t, "amd64", strings.Replace(src, "s[0]>0", "len(s)>0 && s[0]>0", 1))
	var stages []proof.Kind
	r = Check(t.Context(), f, time.Minute, func(ctx context.Context, q proof.Query) (solver.Result, error) {
		stages = append(stages, q.Kind)
		return standalone(ctx, q)
	})
	outcomes(t, r, Proven)
	if !slices.Equal(stages, []proof.Kind{proof.Defined, proof.Preconditions, proof.Coverage, proof.Safety}) {
		t.Fatal(stages)
	}
}

func TestReadInputSize(t *testing.T) {
	const src = `package p
const maxInt = int(^uint(0)>>1)
type Box struct{Items []int}
type Request struct{Box *Box}
//proof:requires len(s)==maxInt
//proof:safe
func Safe(s []int)(r int){return len(s)}
//proof:requires len(s)==maxInt
//proof:ensures r==len(s)
func Post(s []int)(r int){return len(s)}
//proof:requires p.Box!=nil && len(p.Box.Items)==maxInt
//proof:safe
//proof:ensures r==maxInt
func Nested(p Request)(r int){return len(p.Box.Items)}
//proof:requires len(s)==maxInt && len(s)==1
//proof:safe
func Contradiction(s []int)(r int){return len(s)}
//proof:requires len(s)==maxInt
//proof:safe
//proof:ensures r==maxInt
func Empty(s []struct{})(r int){return len(s)}
//proof:requires len(s)==2147483647
//proof:safe
//proof:ensures r==len(s)
func Max32(s []int)(r int){return len(s)}
//proof:requires len(s)==1 || len(s)==maxInt
//proof:safe
//proof:ensures r==s[0]
//proof:ensures len(s)==1
//proof:ensures r!=s[0]
func Either(s []int)(r int){return s[0]}
//proof:requires len(s)==1 || len(s)==maxInt
//proof:safe
func Panic(s []int)(r int){if len(s)>1{return s[len(s)]};return}
//proof:requires len(s)==1
//proof:ensures r==s[0]
func One(s []int)(r int){return s[0]}
//proof:requires len(s)==1 || len(s)==maxInt
//proof:safe
func Call(s []int)(r int){return One(s)}
`
	callMatrix(t, map[string]string{"p.go": src}, func(t *testing.T, m map[string]Result) {
		for _, name := range []string{"Safe", "Post", "Nested", "Max32"} {
			r := m[name]
			if name == "Max32" && r.Function.IntBits == 64 {
				outcomes(t, r, Proven, Proven)
				continue
			}
			if name == "Nested" || name == "Max32" {
				outcomes(t, r, Unknown, Unknown)
			} else {
				outcomes(t, r, Unknown)
			}
			if !errors.Is(r.StopReason, witness.ErrSliceSize) {
				t.Fatal(name, r.StopReason)
			}
		}
		outcomes(t, m["Contradiction"], Invalid)
		outcomes(t, m["Empty"], Proven, Proven)

		// Feasibility needs just one usable length. The universal checks
		// must still consider the other length, even when replay cannot.
		r := m["Either"]
		outcomes(t, r, Proven, Proven, Unknown, Violated)
		if !errors.Is(r.Goals[2].Reason, witness.ErrSliceSize) || r.Goals[3].Witnesses[0].Inputs[0].Slice.Length != 1 {
			t.Fatal(r.Goals)
		}
		outcomes(t, m["Panic"], Unknown)
		if !errors.Is(m["Panic"].Goals[0].Reason, witness.ErrSliceSize) {
			t.Fatal(m["Panic"].Goals[0])
		}
		outcomes(t, m["One"], Proven)
		outcomes(t, m["Call"], Unknown)
		var call *targets.CallError
		if !errors.As(m["Call"].StopReason, &call) || !strings.Contains(call.Message, "requires len(s)==1") {
			t.Fatal(m["Call"].StopReason)
		}
	})
}

func TestReadSparseAndLimits(t *testing.T) {
	requireZ3(t)
	for arch, bits := range map[string]int{"386": 32, "amd64": 64} {
		max := int64(1)<<(bits-1) - 1
		// Zero-sized elements allow even MaxInt cells without backing storage.
		src := fmt.Sprintf(`package p
type E struct{}
//proof:requires len(s)==%d
//proof:safe
//proof:ensures false
func Huge(s []E)(r E){return s[len(s)-1]}`, max)
		f := load(t, arch, src)
		for _, solve := range []proof.Solve{nil, standalone} {
			r := Check(t.Context(), f, 10*time.Second, solve)
			outcomes(t, r, Proven, Violated)
			s := r.Goals[1].Witnesses[0].Inputs[0].Slice
			if s.Length != max || len(s.Elements) != 1 || s.Elements[0].Name != strconv.FormatInt(max-1, 10) || s.Elements[0].Fields == nil {
				t.Fatal(s)
			}
		}
		outcomes(t, Check(t.Context(), f, 0, nil), Unknown, Unknown)
		// With nonempty elements the same length cannot witness even
		// the existence of an input. Both goals must stay open.
		wide := load(t, arch, strings.Replace(src, "type E struct{}", "type E int", 1))
		for _, solve := range []proof.Solve{nil, standalone} {
			r := Check(t.Context(), wide, 10*time.Second, solve)
			outcomes(t, r, Unknown, Unknown)
			for _, g := range r.Goals {
				if !errors.Is(g.Reason, witness.ErrSliceSize) || len(g.Witnesses) != 0 {
					t.Fatal(g)
				}
			}
		}
	}
	for _, tc := range []struct{ name, body, reason string }{
		{"paths", strings.Repeat("if b{};", 8), "path limit"},
		{"observations", strings.Repeat("_=s[0];", 1025), "read expansion limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := load(t, "386", "package p\n//proof:requires len(s)>0\n//proof:safe\nfunc F(s []int,b bool)(r int){"+tc.body+"return s[0]}")
			r := Check(t.Context(), f, time.Minute, nil)
			outcomes(t, r, Unknown)
			if !strings.Contains(r.StopReason.Error(), tc.reason) {
				t.Fatal(r.StopReason)
			}
		})
	}
}
