package report

import (
	"fmt"
	"go/scanner"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/iishabakaev/goproof/internal/contract"
)

type packageScope struct {
	files     map[string]bool
	functions map[string]*functionScope // ordinary declarations, including Skipped
}

type functionScope struct {
	fn                      JSONFunction
	requires, ensures, safe map[string][]JSONCondition
}

var solverVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+[^"\r\n]*$`)

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func metadata(d Document) error {
	b, s := d.Build, d.Solver
	if blank(d.GoProof) || blank(*b.Go) || blank(*b.GOOS) || blank(*b.GOARCH) ||
		len(b.Patterns) == 0 || slices.ContainsFunc(b.Patterns, blank) {
		return fmt.Errorf("missing goproof or build metadata")
	}
	sizes := types.SizesFor("gc", *b.GOARCH)
	if sizes == nil || int(sizes.Sizeof(types.Typ[types.Int]))*8 != *b.IntBits {
		return fmt.Errorf("invalid build.goarch %q or intBits %d", *b.GOARCH, *b.IntBits)
	}
	if blank(s.Name) || !solverVersion.MatchString(*s.Version) || len(s.Parameters) == 0 || slices.ContainsFunc(s.Parameters, blank) {
		return fmt.Errorf("invalid solver name, version or parameters")
	}
	if budget, err := time.ParseDuration(s.Budget); err != nil || budget <= 0 {
		return fmt.Errorf("invalid solver.budget %q", s.Budget)
	}
	return nil
}

func scope(d Document) (map[string]packageScope, error) {
	if err := metadata(d); err != nil {
		return nil, err
	}
	pkgs := map[string]packageScope{}
	counts := JSONCounts{ByStatus: map[Status]int{Proven: 0, Violated: 0, Unknown: 0, Invalid: 0, Error: 0}}
	for _, p := range d.Packages {
		if _, ok := pkgs[p.Path]; ok || blank(p.Path) || path.Clean(p.Path) != p.Path ||
			strings.HasPrefix(p.Path, "/") || p.Path == "." || p.Path == ".." || strings.HasPrefix(p.Path, "../") ||
			strings.ContainsAny(p.Path, "\\\r\n\x00") || len(p.Files) == 0 {
			return nil, fmt.Errorf("invalid or duplicate package %q or no files", p.Path)
		}
		pkg := packageScope{map[string]bool{}, map[string]*functionScope{}}
		pkgs[p.Path] = pkg
		for _, file := range p.Files {
			if pkg.files[file] || strings.ContainsAny(file, "/\\\r\n\x00") || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return nil, fmt.Errorf("%s: invalid or duplicate file %q", p.Path, file)
			}
			pkg.files[file] = true
		}
		methods := map[[2]string]bool{}
		sortRecords(p.Functions, func(f JSONFunction) JSONPosition { return f.Pos })
		var previous JSONPosition
		for _, fn := range p.Functions {
			if err := pkg.add(fn, methods, previous); err != nil {
				return nil, fmt.Errorf("%s.%s: %w", p.Path, fn.Name, err)
			}
			previous = fn.Pos
			counts.Functions++
			if fn.Status == Skipped {
				counts.Skipped++
			} else {
				counts.Annotated++
			}
			counts.Goals += len(fn.Goals)
		}
	}
	counts.ByStatus[Proven] = counts.Goals
	if counts.Goals == 0 || !reflect.DeepEqual(counts, d.Counts) {
		return nil, fmt.Errorf("no goals or inconsistent counts")
	}
	return pkgs, nil
}

// Method identity uses the declared base type, independent of pointer
// notation and the local names of receiver type parameters.
func receiverName(text string) string {
	name, args, generic := strings.Cut(strings.TrimPrefix(text, "*"), "[")
	if !token.IsIdentifier(name) || name == "_" {
		return ""
	}
	if generic {
		args, ok := strings.CutSuffix(args, "]")
		if !ok {
			return ""
		}
		for arg := range strings.SplitSeq(args, ",") {
			if !token.IsIdentifier(strings.TrimSpace(arg)) {
				return ""
			}
		}
	}
	return name
}

func (p packageScope) add(fn JSONFunction, methods map[[2]string]bool, previous JSONPosition) error {
	pos := fn.Pos
	if !token.IsIdentifier(fn.Name) || !p.files[pos.File] || pos.Line < 1 || pos.Byte < 1 || pos == previous {
		return fmt.Errorf("invalid declaration or position %+v", pos)
	}
	f := &functionScope{fn, map[string][]JSONCondition{}, map[string][]JSONCondition{}, map[string][]JSONCondition{}}
	if fn.Receiver != "" {
		key := [2]string{receiverName(fn.Receiver), fn.Name}
		if key[0] == "" || methods[key] && fn.Name != "_" {
			return fmt.Errorf("invalid or duplicate method on %q", fn.Receiver)
		}
		methods[key] = true
	} else if fn.Name != "init" {
		if old := p.functions[fn.Name]; old != nil && (fn.Name != "_" || old.fn.Status != Skipped || fn.Status != Skipped) {
			return fmt.Errorf("duplicate function")
		}
		p.functions[fn.Name] = f
	}
	if fn.Status == Skipped {
		if fn.Signature != nil || len(fn.Requires)+len(fn.Goals) != 0 || fn.BuiltinBooleans {
			return fmt.Errorf("Skipped with signature or conditions")
		}
		return nil
	}
	if fn.Status != Proven || fn.Receiver != "" || fn.Name == "init" || fn.Signature == nil || len(fn.Goals) == 0 {
		return fmt.Errorf("invalid %s function, signature or goals", fn.Status)
	}
	sig, err := signature(fn.Signature)
	if err != nil {
		return err
	}
	// Each directive occupies its own line between declarations.
	lines := map[int]bool{}
	usesBuiltin := false
	add := func(kind contract.Directive, c JSONCondition, group map[string][]JSONCondition) error {
		if c.Pos.File != pos.File || c.Pos.Line < 1 || c.Pos.Line >= pos.Line || c.Pos.Byte < 1 ||
			previous.File == pos.File && c.Pos.Line <= previous.Line || lines[c.Pos.Line] {
			return fmt.Errorf("invalid %s position %+v", kind, c.Pos)
		}
		lines[c.Pos.Line] = true
		if kind == contract.Safe {
			if c.Expr != "" || len(group) != 0 {
				return fmt.Errorf("invalid or duplicate safe goal")
			}
			group["safe"] = []JSONCondition{c}
			return nil
		}
		key, builtin, err := tokens(c.Expr, kind, sig)
		if err != nil {
			return fmt.Errorf("invalid %s %q: %w", kind, c.Expr, err)
		}
		// An older writer drops externalConstants. Never infer a builtin
		// binding from its absence, even when both reports lost the field.
		if builtin && !fn.BuiltinBooleans {
			return fmt.Errorf("cannot compare %s %q without builtinBooleans confirmation", kind, c.Expr)
		}
		usesBuiltin = usesBuiltin || builtin
		group[key] = append(group[key], c)
		return nil
	}
	for _, c := range fn.Requires {
		if err := add(contract.Requires, c, f.requires); err != nil {
			return err
		}
	}
	for _, g := range fn.Goals {
		if g.Status != Proven {
			return fmt.Errorf("goal %s", g.Status)
		}
		if g.Kind == "safe" {
			if err := add(contract.Safe, g.Condition, f.safe); err != nil {
				return err
			}
			continue
		}
		if err := add(contract.Ensures, g.Condition, f.ensures); err != nil {
			return err
		}
	}
	if fn.BuiltinBooleans && !usesBuiltin {
		return fmt.Errorf("unexpected builtinBooleans confirmation")
	}
	return nil
}

func resultParameters(s *JSONSignature) []JSONParameter {
	if s.Results != nil {
		return s.Results
	}
	return []JSONParameter{s.Result}
}

func signature(s *JSONSignature) (*types.Signature, error) {
	seen := map[string]bool{}
	var vars []*types.Var
	if s.Results != nil && len(s.Results) < 2 {
		return nil, fmt.Errorf("expected at least two results")
	}
	for _, p := range slices.Concat(s.Inputs, resultParameters(s)) {
		if !token.IsIdentifier(p.Name) || p.Name == "_" || seen[p.Name] {
			return nil, fmt.Errorf("invalid signature parameter %+v", p)
		}
		base := strings.TrimLeft(p.Type, "*")
		depth := len(p.Type) - len(base)
		base, slice := strings.CutPrefix(base, "[]")
		if depth > 64 || slice && depth == 64 || base != "int" && base != "bool" && base != "string" {
			return nil, fmt.Errorf("cannot reconstruct signature type %q from JSON v1", p.Type)
		}
		seen[p.Name] = true
		t := types.Universe.Lookup(base).Type()
		if slice {
			t = types.NewSlice(t)
		}
		for range depth {
			t = types.NewPointer(t)
		}
		vars = append(vars, types.NewParam(token.NoPos, nil, p.Name, t))
	}
	n := len(s.Inputs)
	return types.NewSignatureType(nil, nil, nil, types.NewTuple(vars[:n]...), types.NewTuple(vars[n:]...), false), nil
}

func tokens(text string, kind contract.Directive, sig *types.Signature) (string, bool, error) {
	// Go's scanner skips CR, but a directive cannot contain it.
	if strings.ContainsRune(text, '\r') {
		return "", false, fmt.Errorf("unexpected carriage return")
	}
	fs := token.NewFileSet()
	file := fs.AddFile("", -1, len(text))
	expr, err := contract.Parse(text, file.Pos(0), fs)
	if err != nil {
		return "", false, err
	}
	checked, err := contract.Check(expr, kind, sig, fs)
	if err != nil {
		return "", false, err
	}
	// Preserve whitespace inside string tokens and separate operators so
	// that two unary minuses never become a decrement.
	var sc scanner.Scanner
	sc.Init(file, []byte(text), nil, 0)
	var parts []string
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF || tok == token.SEMICOLON {
			break
		}
		if lit == "" {
			lit = tok.String()
		}
		parts = append(parts, lit)
	}
	return strings.Join(parts, " "), checked.UsesBuiltinBool(), nil
}
