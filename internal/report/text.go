package report

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"
	"time"

	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
	"github.com/iishabakaev/goproof/internal/witness"
)

// Run describes the configured invocation even when no function reaches the solver.
// Leave SolverVersion empty if unavailable. Text never probes the solver.
type Run struct {
	GoProofVersion, Solver, SolverVersion string
	Parameters                            []string
	Budget                                time.Duration
}

type entry struct {
	pkg  string
	pos  token.Position
	text string
}

func compareEntry(a, b entry) int {
	return cmp.Or(cmp.Compare(a.pkg, b.pkg), cmp.Compare(a.pos.Filename, b.pos.Filename),
		cmp.Compare(a.pos.Line, b.pos.Line), cmp.Compare(a.pos.Column, b.pos.Column), cmp.Compare(a.text, b.text))
}

// Text formats a Summary from Summarize. A goal and its evidence stay together
// at the directive's physical position, regardless of where execution returned.
func Text(s Summary, run Run) string {
	var out strings.Builder
	b := s.Load.Build
	fmt.Fprintf(&out, "GoProof=%s Go=%s GOOS=%s GOARCH=%s int=%d cgo=%t GOFLAGS=%q\n",
		version(run.GoProofVersion), version(b.GoVersion), b.GOOS, b.GOARCH, b.IntBits, b.Cgo, b.GOFLAGS)
	fmt.Fprintf(&out, "tags=%q patterns=%q\n", sorted(b.Tags), sorted(b.Patterns))
	var rows []entry
	add := func(pkg string, pos token.Position, format string, args ...any) {
		rows = append(rows, entry{pkg, pos, fmt.Sprintf(format, args...)})
	}
	for _, errs := range [][]error{s.Load.Errors, s.Errors} {
		for _, err := range errs {
			add("", token.Position{}, "Error: %v", err)
		}
	}
	for _, p := range s.Load.Packages {
		for _, err := range p.Errors {
			add(p.Path, token.Position{}, "Error: %v", err)
		}
		for _, file := range p.Selected {
			add(p.Path, token.Position{Filename: file}, "file %s", file)
		}
	}
	for _, d := range s.FileInvalid {
		add(d.Package, d.Position, "%s: Invalid: %s", d.Position, d.Message)
	}
	var observed []string
	open := 0
	for _, f := range s.Functions {
		src := f.Function
		pkg := src.Package
		pos := pkg.FileSet.PositionFor(src.Decl.Pos(), false)
		name := pkg.TypesInfo.Defs[src.Decl.Name].Pkg().Name() + "." + src.Decl.Name.Name
		open += len(f.Open)
		add(pkg.Path, pos, "%s: function %s: %s open=%d", pos, name, outcome(string(f.Status), f.StopReason), len(f.Open))
		if f.Version != "" || f.Parameters != nil {
			observed = append(observed, solverLine(run.Solver, f.Version, f.Parameters, f.Budget))
		}
		if f.StopReason != nil {
			add(pkg.Path, pos, "%s: %s stopped: %v", pos, name, f.StopReason)
		}
		for _, err := range f.Errors {
			add(pkg.Path, pos, "%s: Error %s: %v", pos, name, err)
		}
		for _, d := range src.Diagnostics {
			add(pkg.Path, d.Position, "%s: %s %s: %s", d.Position, f.Status, name, d.Message)
		}
		for _, r := range src.Requires {
			add(pkg.Path, r.Position, "%s: %s requires %s", r.Position, name, r.Directive.Expr)
		}
		for _, g := range f.Goals {
			add(pkg.Path, g.Position, "%s", goalText(f, g, name))
		}
		// A missing verification result must not hide a selected goal.
		if f.Status == Error {
			seen := make(map[targets.Key]bool)
			for _, g := range f.Goals {
				seen[g.Key] = true
			}
			for _, g := range src.Goals {
				if !seen[g.Key] {
					add(pkg.Path, g.Position, "%s: Error %s %s: missing result", g.Position, name, g.Label())
				}
			}
		}
	}
	if len(observed) == 0 {
		observed = append(observed, solverLine(run.Solver, run.SolverVersion, run.Parameters, run.Budget))
	}
	for _, line := range slices.Compact(sorted(observed)) {
		fmt.Fprintln(&out, line)
	}
	slices.SortFunc(rows, compareEntry)
	var last string
	for _, r := range rows {
		if r.pkg != last {
			fmt.Fprintf(&out, "package %s\n", r.pkg)
			last = r.pkg
		}
		fmt.Fprintln(&out, r.text)
	}
	fmt.Fprintf(&out, "summary: %s functions=%d open=%d incomplete=%t\n", s.Status, len(s.Functions), open, s.Incomplete)
	return out.String()
}

func solverLine(name, v string, parameters []string, budget time.Duration) string {
	return fmt.Sprintf("solver=%s version=%s parameters=%q budget/function=%s", name, version(v), parameters, budget)
}

func version(v string) string {
	if v == "" {
		return "unavailable"
	}
	return v
}

func sorted(values []string) []string {
	copy := slices.Clone(values)
	slices.Sort(copy)
	return copy
}

func outcome(status string, reason error) string {
	if status == string(Unknown) && errors.Is(reason, context.DeadlineExceeded) {
		return "Unknown(timeout)"
	}
	return status
}

func goalText(f Function, g verify.Goal, name string) string {
	var out strings.Builder
	reason := g.Reason
	if g.Status == verify.Unknown && reason == nil {
		reason = f.StopReason
		if len(f.Function.Diagnostics) > 0 {
			reason = errors.New(f.Function.Diagnostics[0].Message)
		}
	}
	fmt.Fprintf(&out, "%s: %s %s %s", g.Position, outcome(string(g.Status), reason), name, g.Label())
	if g.Status == verify.Unknown {
		out.WriteString(" (open)")
		if reason == nil || reason.Error() == "" {
			reason = errors.New("reason unavailable")
		}
	}
	if reason != nil {
		fmt.Fprintf(&out, ": %v", reason)
	}
	var details []entry
	for _, i := range g.Issues {
		details = append(details, entry{pos: i.ReturnPos, text: fmt.Sprintf("  %s: %s: %v", i.ReturnPos, outcome(string(i.Status), i.Reason), i.Reason)})
	}
	for _, w := range g.Witnesses {
		pos := w.ReturnPos
		if w.Failure != nil {
			pos = w.Failure.Position
		}
		details = append(details, entry{pos: pos, text: witnessText(f, name, w)})
	}
	slices.SortFunc(details, compareEntry)
	for _, d := range details {
		out.WriteByte('\n')
		out.WriteString(d.text)
	}
	return out.String()
}

func witnessText(f Function, name string, w *witness.Witness) string {
	var out strings.Builder
	if w.Failure != nil {
		fmt.Fprintf(&out, "  %s: Violated %s (%s): %s\n    %s: %s\n", w.Failure.Position, name, w.Failure.Phase, &w.Failure.Access, w.ConditionPos, w.Label())
	} else {
		fmt.Fprintf(&out, "  %s: Violated %s\n    %s: %s\n", w.ReturnPos, name, w.ConditionPos, w.Condition)
	}
	values := make(map[string]witness.Input, len(w.Inputs))
	for _, i := range w.Inputs {
		values[i.Name] = i
	}
	var inputs []string
	for param := range f.Function.Signature.Params().Variables() {
		inputs = append(inputs, param.Name()+"="+values[param.Name()].Text())
	}
	if len(inputs) > 0 {
		fmt.Fprintf(&out, "    %s\n", strings.Join(inputs, " "))
	}
	pkg := f.Function.Package
	for _, b := range w.Path.Branches {
		start := pkg.FileSet.PositionFor(b.Cond.Pos(), false)
		end := pkg.FileSet.PositionFor(b.Cond.End(), false)
		for _, file := range pkg.Files {
			if file.Name == start.Filename {
				fmt.Fprintf(&out, "    %s: %t\n", file.Source[start.Offset:end.Offset], b.Taken)
				break
			}
		}
	}
	if w.Failure != nil {
		if !w.ReturnPos.IsValid() {
			return strings.TrimSuffix(out.String(), "\n")
		}
		fmt.Fprintf(&out, "    return %s\n", w.ReturnPos)
	}
	out.WriteString("    " + w.ResultText())
	return out.String()
}
