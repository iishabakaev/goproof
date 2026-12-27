package report

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
)

type comparisonInput struct {
	doc      Document
	packages map[string]packageScope
}

func comparisonInputOf(data []byte) (comparisonInput, error) {
	d, err := readDocument(data)
	if err != nil {
		return comparisonInput{}, err
	}
	pkgs, err := scope(d)
	return comparisonInput{d, pkgs}, err
}

// Compare checks eligibility before configuration and scope. The returned
// code is specific to comparison, independent of analysis exit codes.
func Compare(base, head []byte) (string, int) {
	a, err := comparisonInputOf(base)
	if err != nil {
		return fmt.Sprintf("BASE: %v\n", err), 3
	}
	b, err := comparisonInputOf(head)
	if err != nil {
		return fmt.Sprintf("HEAD: %v\n", err), 3
	}
	if diff := configurationDiff(a.doc, b.doc); diff != "" {
		return diff, 2
	}
	var out strings.Builder
	for _, pkg := range keys(a.packages, b.packages) {
		old, now := a.packages[pkg], b.packages[pkg]
		if old.files == nil {
			fmt.Fprintf(&out, "%s package added\n", pkg)
		}
		if now.files == nil {
			fmt.Fprintf(&out, "%s package removed\n", pkg)
		}
		for _, file := range keys(old.files, now.files) {
			if !old.files[file] {
				fmt.Fprintf(&out, "%s file added %s\n", pkg, file)
			}
			if !now.files[file] {
				fmt.Fprintf(&out, "%s file removed %s\n", pkg, file)
			}
		}
		for _, name := range keys(old.functions, now.functions) {
			functionDiff(&out, pkg+"."+name, old.functions[name], now.functions[name])
		}
	}
	if out.Len() > 0 {
		return out.String(), 1
	}
	return "scope unchanged\n", 0
}

func keys[V any](a, b map[string]V) []string {
	all := slices.AppendSeq(slices.Collect(maps.Keys(a)), maps.Keys(b))
	slices.Sort(all)
	return slices.Compact(all)
}

func configurationDiff(a, b Document) string {
	var out strings.Builder
	field := func(name string, x, y any) {
		if !reflect.DeepEqual(x, y) {
			fmt.Fprintf(&out, "%s: %#v -> %#v\n", name, x, y)
		}
	}
	set := func(s []string) []string { return slices.Compact(slices.Sorted(slices.Values(s))) }
	x, y := a.Build, b.Build
	field("goproof", a.GoProof, b.GoProof)
	field("build.go", *x.Go, *y.Go)
	field("build.goos", *x.GOOS, *y.GOOS)
	field("build.goarch", *x.GOARCH, *y.GOARCH)
	field("build.intBits", *x.IntBits, *y.IntBits)
	field("build.cgo", *x.Cgo, *y.Cgo)
	field("build.goFlags", *x.GoFlags, *y.GoFlags)
	field("build.tags", set(x.Tags), set(y.Tags))
	field("build.patterns", set(x.Patterns), set(y.Patterns))
	field("solver.name", a.Solver.Name, b.Solver.Name)
	field("solver.version", *a.Solver.Version, *b.Solver.Version)
	field("solver.parameters", a.Solver.Parameters, b.Solver.Parameters)
	field("solver.budget", a.Solver.Budget, b.Solver.Budget)
	return out.String()
}

func location(p JSONPosition) string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Byte) }

func functionDiff(out *strings.Builder, name string, a, b *functionScope) {
	if a == nil {
		a = &functionScope{}
	}
	if b == nil {
		b = &functionScope{}
	}
	x, y := a.fn, b.fn
	switch {
	case x.Status != Proven && y.Status != Proven:
		return
	case x.Status == Skipped || y.Status == Skipped:
		fmt.Fprintf(out, "%s %s %s -> %s %s\n", name, x.Status, location(x.Pos), y.Status, location(y.Pos))
	case x.Status == "":
		fmt.Fprintf(out, "%s function added %s\n", name, location(y.Pos))
	case y.Status == "":
		fmt.Fprintf(out, "%s function removed %s\n", name, location(x.Pos))
	default:
		if x.Pos.File != y.Pos.File {
			fmt.Fprintf(out, "%s moved %s -> %s\n", name, location(x.Pos), location(y.Pos))
		}
		if !reflect.DeepEqual(x.Signature, y.Signature) {
			fmt.Fprintf(out, "%s signature %s %s -> %s %s\n", name, location(x.Pos), signatureText(x.Signature), location(y.Pos), signatureText(y.Signature))
		}
	}
	conditions := func(kind string, old, now map[string][]JSONCondition) {
		for _, key := range keys(old, now) {
			left, right := old[key], now[key]
			if len(left) == len(right) {
				continue
			}
			sign, entries := "-", left
			if len(right) > len(left) {
				sign, entries = "+", right
			}
			sortRecords(entries, func(c JSONCondition) JSONPosition { return c.Pos })
			var positions []string
			for _, c := range entries {
				positions = append(positions, location(c.Pos))
			}
			expr := ""
			if kind != "safe" {
				expr = " " + entries[0].Expr
			}
			fmt.Fprintf(out, "%s %s %s %s%s (%d -> %d)\n", name, kind, sign, strings.Join(positions, ", "), expr, len(left), len(right))
		}
	}
	conditions("requires", a.requires, b.requires)
	conditions("ensures", a.ensures, b.ensures)
	conditions("safe", a.safe, b.safe)
}

func signatureText(s *JSONSignature) string {
	parameters := func(ps []JSONParameter) string {
		parts := make([]string, len(ps))
		for i, p := range ps {
			parts[i] = p.Name + " " + p.Type
		}
		return "(" + strings.Join(parts, ", ") + ")"
	}
	return parameters(s.Inputs) + " " + parameters(resultParameters(s))
}
