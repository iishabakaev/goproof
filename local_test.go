package goproof_test

import (
	"strings"
	"testing"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func TestLocalSliceAPI(t *testing.T) {
	requireSolver(t)
	const src = `package demo
//proof:requires n==1 && k==0
//proof:ensures k<0 || k>=n || r==k
//proof:ensures (0<=k && k<n) || r==-1
func Lookup(n,k int)(r int){
 a:=make([]int,n)
 for i:=range a {a[i]=i}
 if k<0 || k>=len(a) {return -1}
 return a[k]
}
`
	for _, arch := range []string{"386", "amd64"} {
		for _, tc := range []struct {
			replacement string
			status      report.Status
		}{
			{"a[i]=i", report.Proven},
			{"a[i]=i+1", report.Violated},
			{"a[i+1]=i", report.Violated},
			{"a[i]=a[i]+1", report.Unknown},
		} {
			cfg := module(t, strings.Replace(src, "a[i]=i", tc.replacement, 1))
			cfg.Env = append(cfg.Env, "GOOS=linux", "GOARCH="+arch)
			d, err := goproof.Check(t.Context(), cfg, ".")
			if err != nil || d.Schema != 1 || d.Status != tc.status || d.Counts.Goals != 2 || d.Proven() != (tc.status == report.Proven) {
				t.Fatal(arch, tc, d, err)
			}
			if tc.status != report.Violated {
				continue
			}
			goals := d.Packages[0].Functions[0].Goals
			w := goals[0].Witnesses[0]
			if tc.replacement == "a[i]=i+1" {
				if goals[1].Status != report.Proven || goals[0].Pos.Line != 3 || w.ReturnPos.Line != 9 || w.Result != "1" || w.Failure != nil || len(w.Branches) != 1 || w.Branches[0].Taken {
					t.Fatal(goals)
				}
			} else if goals[1].Status != report.Violated || w.Failure == nil || w.Failure.Iteration != "0" || w.Failure.Index != "1" || w.Failure.Pos.Line != 7 || w.Result != nil || w.ReturnPos.Line != 0 {
				t.Fatal(goals)
			}
		}
	}
}
