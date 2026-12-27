package report

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"io"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/iishabakaev/goproof/internal/concrete"
	"github.com/iishabakaev/goproof/internal/directive"
	"github.com/iishabakaev/goproof/internal/subset"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
	"github.com/iishabakaev/goproof/internal/witness"
)

// WriteJSON writes a single snapshot of Summarize without querying the solver.
func WriteJSON(w io.Writer, s Summary, run Run) error {
	d, err := Snapshot(s, run)
	if err != nil {
		return err
	}
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	n, err := w.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

// Snapshot builds the public result without retaining the loaded syntax trees.
func Snapshot(s Summary, run Run) (Document, error) {
	b := s.Load.Build
	d := Document{Schema: SchemaVersion, GoProof: run.GoProofVersion, Status: s.Status, Incomplete: s.Incomplete,
		Build:       JSONBuild{Tags: append([]string{}, b.Tags...), Patterns: append([]string{}, b.Patterns...)},
		Solver:      JSONSolver{Name: run.Solver, Budget: run.Budget.String(), Parameters: append([]string{}, run.Parameters...)},
		Counts:      JSONCounts{ByStatus: map[Status]int{Proven: 0, Violated: 0, Unknown: 0, Invalid: 0, Error: 0}},
		Diagnostics: []JSONDiagnostic{}, Packages: []JSONPackage{}}
	// go env can fail before supplying even the cgo and GOFLAGS defaults.
	if b.GoVersion != "" {
		d.Build.Go = &b.GoVersion
		d.Build.Cgo = &b.Cgo
		d.Build.GoFlags = &b.GOFLAGS
	}
	if b.GOOS != "" {
		d.Build.GOOS = &b.GOOS
	}
	if b.GOARCH != "" {
		d.Build.GOARCH = &b.GOARCH
	}
	if b.IntBits != 0 {
		d.Build.IntBits = &b.IntBits
	}
	for _, errs := range [][]error{s.Load.Errors, s.Errors} {
		for _, err := range errs {
			d.Diagnostics = append(d.Diagnostics, JSONDiagnostic{Message: err.Error()})
		}
	}
	sortDiagnostics(d.Diagnostics)

	byPath := map[string]int{}
	for _, p := range s.Load.Packages {
		index, exists := byPath[p.Path]
		if !exists {
			index = len(d.Packages)
			byPath[p.Path] = index
			d.Packages = append(d.Packages, JSONPackage{Path: p.Path, Files: []string{}, Diagnostics: []JSONDiagnostic{}, Functions: []JSONFunction{}})
		}
		pkg := &d.Packages[index]
		if exists {
			pkg.Diagnostics = append(pkg.Diagnostics, JSONDiagnostic{Message: "ambiguous package path"})
		}
		for _, file := range p.Selected {
			if len(p.Errors) == 0 && p.Path != "" {
				file = filepath.Base(file)
			}
			pkg.Files = append(pkg.Files, file)
		}

		for _, err := range p.Errors {
			pkg.Diagnostics = append(pkg.Diagnostics, JSONDiagnostic{Message: err.Error()})
		}

	}
	for _, issue := range s.FileInvalid {
		pkg := &d.Packages[byPath[issue.Package]]
		pkg.Diagnostics = append(pkg.Diagnostics, diagnostic(issue))
	}

	// Missing observations (e.g. unsupported functions) do not contradict
	// observations from checks that reached the solver.
	var versionsDiffer, parametersDiffer bool
	var params []string
	for _, f := range s.Functions {
		if f.Version != "" {
			if d.Solver.Version != nil && *d.Solver.Version != f.Version {
				versionsDiffer = true
			}
			// A pointer into f would keep its package and syntax trees alive
			// for as long as a caller holds the report.
			d.Solver.Version = new(f.Version)
		}
		if f.Parameters != nil {
			if params != nil && !slices.Equal(params, f.Parameters) {
				parametersDiffer = true
			}
			params = f.Parameters
		}
	}
	if versionsDiffer {
		d.Solver.Version = nil
	}
	if params != nil && !parametersDiffer {
		d.Solver.Parameters = slices.Clone(params)
	}
	for _, f := range s.Functions {
		fn, err := jsonFunction(f, b.IntBits)
		if err != nil {
			return Document{}, err
		}
		if versionsDiffer && f.Version != "" || parametersDiffer && f.Parameters != nil {
			fn.Diagnostics = append(fn.Diagnostics, JSONDiagnostic{Message: fmt.Sprintf("inconsistent solver metadata: version=%q parameters=%q", f.Version, f.Parameters), Pos: &fn.Pos})
		}
		sortDiagnostics(fn.Diagnostics)
		pkg := &d.Packages[byPath[f.Function.Package.Path]]
		pkg.Functions = append(pkg.Functions, fn)
		c := &d.Counts
		c.Functions++
		if fn.Status == Skipped {
			c.Skipped++
		}
		for _, g := range fn.Goals {
			c.Goals++
			c.ByStatus[g.Status]++
		}
	}
	d.Counts.Annotated = d.Counts.Functions - d.Counts.Skipped
	d.Counts.Open = d.Counts.ByStatus[Unknown]
	for i := range d.Packages {
		p := &d.Packages[i]
		slices.Sort(p.Files)
		sortDiagnostics(p.Diagnostics)
		sortRecords(p.Functions, func(f JSONFunction) JSONPosition { return f.Pos })
	}
	sortRecords(d.Packages, func(p JSONPackage) JSONPosition { return JSONPosition{File: p.Path} })
	return d, nil
}

func position(p token.Position) JSONPosition {
	return JSONPosition{File: filepath.Base(p.Filename), Line: p.Line, Byte: p.Column}
}

func diagnostic(d targets.Diagnostic) JSONDiagnostic {
	return JSONDiagnostic{Message: d.Message, Pos: new(position(d.Position))}
}

func reasonDiagnostic(err error, pos JSONPosition) JSONDiagnostic {
	var limit *subset.Unknown
	if errors.As(err, &limit) {
		pos = position(limit.Position)
	}
	var call *targets.CallError
	var undef *witness.Undefined
	if errors.As(err, &undef) {
		pos = position(undef.Position)
	}
	if errors.As(err, &call) {
		pos = position(call.Position)
	}
	return JSONDiagnostic{Message: err.Error(), Pos: &pos}
}

func sortDiagnostics(ds []JSONDiagnostic) {
	slices.SortFunc(ds, func(a, b JSONDiagnostic) int {
		key := func(d JSONDiagnostic) entry {
			e := entry{text: d.Message}
			if p := d.Pos; p != nil {
				e.pos = token.Position{Filename: p.File, Line: p.Line, Column: p.Byte}
			}
			return e
		}
		if n := compareEntry(key(a), key(b)); n != 0 {
			return n
		}
		return compareContent(a, b)
	})
}

// Break ties by the complete wire record. These records contain only
// JSON-safe values, and WriteJSON checks encoding of the final document.
func compareContent[T any](a, b T) int {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Compare(left, right)
}

func sortRecords[T any](items []T, pos func(T) JSONPosition) {
	slices.SortFunc(items, func(a, b T) int {
		x, y := pos(a), pos(b)
		if n := cmp.Or(cmp.Compare(x.File, y.File), cmp.Compare(x.Line, y.Line), cmp.Compare(x.Byte, y.Byte)); n != 0 {
			return n
		}
		return compareContent(a, b)
	})
}

func jsonFunction(f Function, bits int) (JSONFunction, error) {
	src := f.Function
	fn := JSONFunction{Name: src.Decl.Name.Name, ExternalConstants: src.DependentContract(), Pos: position(src.Package.FileSet.PositionFor(src.Decl.Pos(), false)), Status: f.Status,
		Diagnostics: []JSONDiagnostic{}, Requires: []JSONCondition{}, Goals: []JSONGoal{}}
	sig := src.Signature
	if recv := sig.Recv(); recv != nil {
		fn.Receiver = types.TypeString(recv.Type(), types.RelativeTo(recv.Pkg()))
	}
	if src.Status != targets.Skipped && sig.Recv() == nil && sig.TypeParams().Len() == 0 && !sig.Variadic() && sig.Results().Len() > 0 {
		fn.Signature = &JSONSignature{Inputs: []JSONParameter{}}
		for p := range sig.Params().Variables() {
			fn.Signature.Inputs = append(fn.Signature.Inputs, JSONParameter{Name: p.Name(), Type: p.Type().String()})
		}
		for r := range sig.Results().Variables() {
			if r.Name() == "" {
				fn.Signature = nil
				break
			}
			param := JSONParameter{Name: r.Name(), Type: r.Type().String()}
			if sig.Results().Len() == 1 {
				fn.Signature.Result = param
			} else {
				fn.Signature.Results = append(fn.Signature.Results, param)
			}
		}
	}
	for _, issue := range src.Diagnostics {
		fn.Diagnostics = append(fn.Diagnostics, diagnostic(issue))
	}
	for _, err := range f.Errors {
		fn.Diagnostics = append(fn.Diagnostics, reasonDiagnostic(err, fn.Pos))
	}
	if f.StopReason != nil {
		fn.Diagnostics = append(fn.Diagnostics, reasonDiagnostic(f.StopReason, fn.Pos))
	}
	condition := func(c targets.Condition) JSONCondition {
		if !fn.ExternalConstants && c.Checked != nil && c.Checked.UsesBuiltinBool() {
			fn.BuiltinBooleans = true
		}
		return JSONCondition{Expr: c.Directive.Expr, Pos: position(c.Position)}
	}
	for _, r := range src.Requires {
		fn.Requires = append(fn.Requires, condition(r))
	}
	sortRecords(fn.Requires, func(c JSONCondition) JSONPosition { return c.Pos })

	results := make(map[targets.Key]verify.Goal, len(f.Goals))
	for _, g := range f.Goals {
		results[g.Key] = g
	}
	for _, c := range src.Goals {
		g := JSONGoal{Condition: condition(c), Status: Error, Diagnostics: []JSONDiagnostic{}, Witnesses: []JSONWitness{}}
		if c.Directive.Kind == directive.Safe {
			g.Kind = "safe"
		}
		if result, ok := results[c.Key]; ok {
			switch status := Status(result.Status); status {
			case Proven, Violated, Unknown, Invalid, Error:
				g.Status = status
			}
			if result.Reason != nil {
				g.Diagnostics = append(g.Diagnostics, reasonDiagnostic(result.Reason, g.Pos))
			}
			for _, issue := range result.Issues {
				g.Diagnostics = append(g.Diagnostics, JSONDiagnostic{Message: issue.Reason.Error(), Pos: new(position(issue.ReturnPos)), PathIndex: new(issue.PathIndex), Status: Status(issue.Status)})
			}
			for _, w := range result.Witnesses {
				record, err := jsonWitness(src, w, bits)
				if err != nil {
					return JSONFunction{}, err
				}
				g.Witnesses = append(g.Witnesses, record)
			}
		} else if src.Status == targets.Invalid || src.Status == targets.Unknown {
			g.Status = f.Status
		} else {
			g.Diagnostics = append(g.Diagnostics, JSONDiagnostic{Message: "missing result", Pos: &g.Pos})
		}
		sortDiagnostics(g.Diagnostics)
		sortRecords(g.Witnesses, func(w JSONWitness) JSONPosition {
			if w.Failure != nil {
				return w.Failure.Pos
			}
			return w.ReturnPos
		})
		fn.Goals = append(fn.Goals, g)
	}
	sortRecords(fn.Goals, func(g JSONGoal) JSONPosition { return g.Pos })
	return fn, nil
}

func jsonValue(v concrete.Value, bits int) (any, error) {
	if v.Kind == types.Bool {
		return v.Bool, nil
	}
	if v.Kind == types.String {
		return v.Text(), nil
	}
	if v.Kind != types.Int || bits != 64 && (bits != 32 || int64(int32(v.Int)) != v.Int) {
		return nil, fmt.Errorf("invalid witness value for %d-bit build", bits)
	}
	return v.Text(), nil
}

func jsonInput(in witness.Input, bits int) (JSONInput, error) {
	switch {
	case in.Pointer != nil:
		v, err := jsonInput(*in.Pointer, bits)
		return JSONInput{Name: in.Name, Value: map[string]any{"pointee": v.Value}}, err
	case in.Slice != nil:
		elements := make([]JSONInput, 0, len(in.Slice.Elements))
		for _, elem := range in.Slice.Elements {
			v, err := jsonInput(elem, bits)
			if err != nil {
				return JSONInput{}, err
			}
			elements = append(elements, v)
		}
		return JSONInput{Name: in.Name, Value: map[string]any{"length": strconv.FormatInt(in.Slice.Length, 10), "elements": elements}}, nil
	case in.Value.Kind == subset.Reference:
		return JSONInput{Name: in.Name, Value: map[string]any{"nil": true}}, nil
	}
	if in.Fields == nil {
		value, err := jsonValue(in.Value, bits)
		return JSONInput{Name: in.Name, Value: value}, err
	}
	fields := make([]JSONInput, len(in.Fields))
	for i, field := range in.Fields {
		v, err := jsonInput(field, bits)
		if err != nil {
			return JSONInput{}, err
		}
		fields[i] = v
	}
	return JSONInput{Name: in.Name, Value: fields}, nil
}

func jsonWitness(f targets.Function, w *witness.Witness, bits int) (JSONWitness, error) {
	out := JSONWitness{Inputs: []JSONInput{}, Branches: []JSONBranch{}}
	if a := w.Failure; a != nil {
		out.Failure = &JSONFailure{Phase: a.Phase, Kind: "nilDereference", Pos: position(a.Position)}
		if a.Access.Local == subset.Allocate {
			out.Failure.Kind = "negativeLength"
			out.Failure.Length = strconv.FormatInt(a.Access.Length, 10)
		} else if a.Access.Index != "" {
			out.Failure.Kind = "indexOutOfRange"
			out.Failure.Index = a.Access.Index
			out.Failure.Length = strconv.FormatInt(a.Access.Length, 10)
			out.Failure.Iteration = a.Access.Iteration
		}
	}
	if w.Failure != nil && w.Failure.Phase == "body" {
		if len(w.Results) != 0 || w.ReturnPos.IsValid() {
			return JSONWitness{}, fmt.Errorf("unexpected return on panic")
		}
	} else {
		if len(w.Results) != f.Signature.Results().Len() {
			return JSONWitness{}, fmt.Errorf("wrong witness result count")
		}
		out.ReturnPos = position(w.ReturnPos)
	}
	results := make([]any, len(w.Results))
	for i, r := range w.Results {
		v, err := jsonInput(r, bits)
		if err != nil {
			return JSONWitness{}, err
		}
		results[i] = v.Value
	}
	if len(results) == 1 {
		out.Result = results[0]
	} else if len(results) > 0 {
		out.Result = results
	}
	values := make(map[string]witness.Input, len(w.Inputs))
	for _, in := range w.Inputs {
		values[in.Name] = in
	}
	for p := range f.Signature.Params().Variables() {
		v, err := jsonInput(values[p.Name()], bits)
		if err != nil {
			return JSONWitness{}, err
		}
		out.Inputs = append(out.Inputs, v)
	}
	pkg := f.Package
	for _, b := range w.Path.Branches {
		start := pkg.FileSet.PositionFor(b.Cond.Pos(), false)
		end := pkg.FileSet.PositionFor(b.Cond.End(), false)
		for _, file := range pkg.Files {
			if file.Name == start.Filename {
				out.Branches = append(out.Branches, JSONBranch{
					Condition: JSONCondition{Expr: string(file.Source[start.Offset:end.Offset]), Pos: position(start)},
					Taken:     b.Taken,
				})
				break
			}
		}
	}
	return out, nil
}
