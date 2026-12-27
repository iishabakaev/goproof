// Package analyzer checks GoProof contracts in a typed go/analysis pass.
package analyzer

import (
	"context"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/proof"
	"github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
	"github.com/iishabakaev/goproof/internal/witness"
)

// New gives each function its own budget. Zero expires immediately.
// A nil solve selects local Z3 and enables in-memory reuse of complete
// proofs of self-contained functions across passes of this analyzer.
func New(budget time.Duration, solve proof.Solve) *analysis.Analyzer {
	var cache verify.Cache
	return &analysis.Analyzer{
		Name: "goproof",
		Doc:  "check contracts in //proof: directives",
		Run: func(pass *analysis.Pass) (any, error) {
			input, err := targets.FromPass(pass)
			if err != nil {
				return nil, fmt.Errorf("Error: %w", err)
			}
			if pass.Report == nil {
				return nil, fmt.Errorf("Error: missing diagnostic sink in analysis pass")
			}
			ctx := context.Background()
			// Drivers visit many packages without any checkable contracts.
			ready := func(f targets.Function) bool { return f.Status == targets.Ready }
			if solver.BundledVersion != "" && solve == nil && budget > 0 && slices.ContainsFunc(input.Functions, ready) {
				var release func()
				ctx, release, err = solver.Prepare(ctx)
				if err != nil {
					return nil, fmt.Errorf("Error: %w", err)
				}
				defer release()
			}
			results := cache.CheckAll(ctx, input.Functions, budget, solve)
			summary := report.Summarize(input, results)
			diagnose(pass, summary)
			return nil, errors.Join(summary.Errors...)
		},
	}
}

func diagnose(pass *analysis.Pass, summary report.Summary) {
	// FromPass supplies one package. Map physical offsets back into the
	// driver's file set even when //line changes the apparent filename.
	files := make(map[string]loader.File)
	for _, file := range summary.Load.Packages[0].Files {
		files[file.Name] = file
	}
	pos := func(p token.Position) token.Pos {
		return files[p.Filename].AST.FileStart + token.Pos(p.Offset)
	}
	issuePos := func(reason error, fallback token.Pos) token.Pos {
		var limit *subset.Unknown
		if errors.As(reason, &limit) {
			return pos(limit.Position)
		}
		var call *targets.CallError
		if errors.As(reason, &call) {
			return pos(call.Position)
		}
		return fallback
	}
	reportAt := func(at token.Pos, format string, args ...any) {
		message := fmt.Sprintf(format, args...)
		// Solver stderr may contain multiple lines. A driver expects one issue.
		if strings.ContainsAny(message, "\r\n") {
			message = strings.Join(strings.FieldsFunc(message, func(r rune) bool { return r == '\r' || r == '\n' }), " ")
		}
		if physical := pass.Fset.PositionFor(at, false); physical != pass.Fset.Position(at) {
			message += " (" + physical.String() + ")"
		}
		pass.Reportf(at, "%s", message)
	}
	for _, d := range summary.FileInvalid {
		reportAt(pos(d.Position), "Invalid: %s", d.Message)
	}
	for _, f := range summary.Functions {
		src := f.Function
		name := pass.Pkg.Name() + "." + src.Decl.Name.Name
		for _, d := range src.Diagnostics {
			reportAt(pos(d.Position), "%s %s: %s", f.Status, name, d.Message)
		}
		if src.Status != targets.Ready {
			continue
		}
		if f.Status == report.Invalid {
			// The conjunction failed. No single requires is necessarily wrong.
			at := src.Decl.Pos()
			if len(src.Requires) > 0 {
				at = src.Requires[0].Directive.Pos
			}
			var undef *witness.Undefined
			if errors.As(f.StopReason, &undef) {
				at = pos(undef.Position)
			}
			reportAt(at, "Invalid %s: %v", name, f.StopReason)
			continue
		}
		// Errors include replay failures even on otherwise settled goals.
		for _, err := range f.Errors {
			reportAt(issuePos(err, src.Decl.Pos()), "Error %s: %v", name, err)
		}
		for _, g := range f.Goals {
			switch g.Status {
			case verify.Violated:
				// One confirmed path suffices. Drivers may discard Related.
				w := g.Witnesses[0]
				file := files[w.ConditionPos.Filename]
				pass.Report(analysis.Diagnostic{
					Pos:     g.Directive.Pos,
					Message: violation(name, file, w),
				})
			case verify.Unknown:
				at := issuePos(g.Reason, g.Directive.Pos)
				reportAt(at, "%s %s %s: %v", unknown(g.Reason), name, g.Label(), g.Reason)
			}
		}
		// A deadline can interrupt a later path after the last goal was refuted.
		if len(f.Open) == 0 && errors.Is(f.StopReason, context.DeadlineExceeded) {
			reportAt(src.Decl.Pos(), "Unknown(timeout) %s: %v", name, f.StopReason)
		}
	}
}

func unknown(reason error) string {
	if errors.Is(reason, context.DeadlineExceeded) {
		return "Unknown(timeout)"
	}
	return "Unknown"
}

func violation(name string, file loader.File, w *witness.Witness) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Violated %s %s", name, w.Label())
	for _, input := range w.Inputs {
		fmt.Fprintf(&out, " %s=%s", input.Name, input.Text())
	}
	for _, b := range w.Path.Branches {
		start, end := b.Cond.Pos()-file.AST.FileStart, b.Cond.End()-file.AST.FileStart
		cond := string(file.Source[start:end])
		// Keep spaces inside literals. A raw string can span physical lines.
		if !strings.ContainsAny(cond, "\"`") {
			cond = strings.Join(strings.Fields(cond), " ")
		} else if strings.ContainsAny(cond, "\r\n") {
			cond = strconv.Quote(cond)
		}
		fmt.Fprintf(&out, " (%s)=%t", cond, b.Taken)
	}
	if w.Failure != nil {
		kind := "ensures"
		if w.Safe {
			kind = "safe"
		}
		fmt.Fprintf(&out, " %s %s %s", kind, w.ConditionPos, w.Failure)
		if w.ReturnPos.IsValid() {
			fmt.Fprintf(&out, " %s return %s", w.ResultText(), w.ReturnPos)
		}
	} else {
		fmt.Fprintf(&out, " %s ensures %s return %s", w.ResultText(), w.ConditionPos, w.ReturnPos)
	}
	return out.String()
}
