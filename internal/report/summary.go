// Package report summarizes collected targets and verification results.
package report

import (
	"errors"
	"fmt"
	"go/ast"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
)

type Status string

const (
	Proven    Status = "Proven"
	Violated  Status = "Violated"
	Unknown   Status = "Unknown"
	Invalid   Status = "Invalid"
	Error     Status = "Error"
	Skipped   Status = "Skipped"
	NoTargets Status = "NoTargets"
)

type Summary struct {
	Load        loader.Result
	FileInvalid []targets.Diagnostic
	Functions   []Function
	Errors      []error // results that could not be matched to a Ready function
	Status      Status
	Incomplete  bool
}

type Function struct {
	verify.Result // includes the original declaration, diagnostics and all goal details
	Status        Status
	Open          []verify.Goal // Unknown goals, even when a different goal was violated
}

func (s Summary) ExitCode() int {
	switch s.Status {
	case Proven:
		return 0
	case Violated:
		return 1
	case Unknown, NoTargets:
		return 2
	default:
		return 3
	}
}

// Summarize expects one Check result per Ready function from this collection,
// in any order. The returned summary shares read-only data with both inputs.
func Summarize(input targets.Report, results []verify.Result) Summary {
	s := Summary{Load: input.Result, FileInvalid: input.FileInvalid, Status: NoTargets}
	ready := make(map[*ast.FuncDecl]int)
	for i, f := range input.Functions {
		s.Functions = append(s.Functions, Function{Result: verify.Result{Function: f}})
		if f.Status == targets.Ready {
			ready[f.Decl] = i
		}
	}
	for i, r := range results {
		j, ok := ready[r.Function.Decl]
		if !ok {
			s.Errors = append(s.Errors, fmt.Errorf("unexpected or duplicate verification result at index %d", i))
			continue
		}
		source := input.Functions[j]
		if r.Function.Package != source.Package || r.Function.IntBits != source.IntBits {
			s.Errors = append(s.Errors, fmt.Errorf("verification result at index %d belongs to another build", i))
			continue
		}
		delete(ready, r.Function.Decl)
		r.Function = source
		// Appending consistency errors must not overwrite the caller's storage.
		r.Errors = r.Errors[:len(r.Errors):len(r.Errors)]
		s.Functions[j].Result = r
	}
	if len(s.FileInvalid) > 0 {
		s.Status = Invalid
	}
	if s.Load.Incomplete() || len(s.Errors) > 0 {
		s.Status = Error
	}
	for i := range s.Functions {
		f := &s.Functions[i]
		f.summarize()
		s.Status = combine(s.Status, f.Status)
		if f.StopReason != nil && f.Status != Invalid {
			s.Incomplete = true
		}
	}
	s.Incomplete = s.Incomplete || s.Status == Error
	return s
}

func (f *Function) summarize() {
	source := f.Function
	switch source.Status {
	case targets.Skipped:
		f.Status = Skipped
		return
	case targets.Invalid:
		f.Status = Invalid
		return
	case targets.Unknown:
		f.Status = Unknown
		for _, c := range source.Goals {
			f.Goals = append(f.Goals, verify.Goal{Condition: c, Status: verify.Unknown})
		}
	case targets.Ready:
		f.Status = Proven
		if len(source.Goals) == 0 {
			f.Errors = append(f.Errors, errors.New("ready function has no goals"))
		} else if len(f.Goals) != len(source.Goals) {
			f.Errors = append(f.Errors, fmt.Errorf("expected %d goals, received %d", len(source.Goals), len(f.Goals)))
		}
	default:
		f.Status = Error
		f.Errors = append(f.Errors, errors.New("unexpected target status"))
		return
	}

	for i, g := range f.Goals {
		// Check emits exactly one goal per ensures in source order.
		if i < len(source.Goals) && g.Key != source.Goals[i].Key {
			f.Errors = append(f.Errors, fmt.Errorf("unexpected goal at index %d", i))
		}
		switch g.Status {
		case verify.Unknown:
			f.Open = append(f.Open, g)
		case verify.Proven, verify.Violated, verify.Error, verify.Invalid:
		default:
			f.Errors = append(f.Errors, fmt.Errorf("unexpected status %q for goal %d", g.Status, i))
			continue
		}
		f.Status = combine(f.Status, Status(g.Status))
	}
	if f.StopReason != nil {
		f.Status = combine(f.Status, Unknown)
	}
	if len(f.Errors) > 0 {
		f.Status = Error
	}
}

// Skipped contributes no goals. NoTargets is the initial run status only.
func combine(current, next Status) Status {
	switch next {
	case Skipped:
		return current
	case Proven:
		if current == NoTargets {
			return Proven
		}
	case Unknown:
		if current == NoTargets || current == Proven {
			return Unknown
		}
	case Violated:
		if current != Invalid && current != Error {
			return Violated
		}
	case Invalid:
		if current != Error {
			return Invalid
		}
	default:
		return Error
	}
	return current
}
