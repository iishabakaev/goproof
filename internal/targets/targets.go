// Package targets collects contracts from type-checked roots without proving them.
package targets

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/iishabakaev/goproof/internal/contract"
	"github.com/iishabakaev/goproof/internal/directive"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/subset"
)

type Status string

const (
	Ready   Status = "Ready"
	Invalid Status = "Invalid"
	Unknown Status = "Unknown"
	Skipped Status = "Skipped"
)

type Key struct {
	Package, Function, File string
	Offset                  int // byte offset of the directive
}

type Condition struct {
	Key       Key
	Directive directive.Directive
	Position  token.Position
	Checked   *contract.Condition // nil for unsupported signatures
}

type Diagnostic struct {
	Package  string
	Position token.Position
	Message  string
}

type Function struct {
	Package     *loader.Package
	Decl        *ast.FuncDecl
	Signature   *types.Signature
	IntBits     int
	Status      Status
	Diagnostics []Diagnostic
	Requires    []Condition // empty means all typed inputs
	Goals       []Condition // only Ready functions may be verified
}

type Report struct {
	loader.Result // preserves build, selected files and all load errors
	Functions     []Function
	FileInvalid   []Diagnostic // invalid directives without an owning function
}

func (r Report) NoTargets() bool {
	if r.Incomplete() || len(r.FileInvalid) > 0 {
		return false
	}
	for _, f := range r.Functions {
		if f.Status != Skipped {
			return false
		}
	}
	return true
}

func Collect(input loader.Result) Report {
	r := Report{Result: input}
	for i := range r.Packages {
		p := &r.Packages[i]
		if len(p.Errors) > 0 {
			continue
		}
		for _, file := range p.Files {
			ds, problems := directive.Scan(p.FileSet, file.AST, file.Source)
			invalid := make(map[*ast.FuncDecl][]Diagnostic)
			for _, issue := range problems {
				d := Diagnostic{p.Path, p.FileSet.PositionFor(issue.Pos, false), issue.Message}
				if issue.Func == nil {
					r.FileInvalid = append(r.FileInvalid, d)
				} else {
					invalid[issue.Func] = append(invalid[issue.Func], d)
				}
			}
			for _, decl := range file.AST.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					continue
				}
				f := Function{
					Package: p, Decl: fn,
					Signature: p.TypesInfo.Defs[fn.Name].Type().(*types.Signature),
					IntBits:   r.Build.IntBits, Diagnostics: invalid[fn],
				}
				switch {
				case len(f.Diagnostics) > 0:
					f.Status = Invalid
				case len(ds[fn]) == 0:
					f.Status = Skipped
				default:
					f.collect(ds[fn])
				}
				r.Functions = append(r.Functions, f)
			}
		}
	}
	return r
}

func (f *Function) collect(ds []directive.Directive) {
	p := f.Package
	// Check only the signature first. A body issue must not mask a bad contract.
	header := *f.Decl
	header.Body = &ast.BlockStmt{}
	issue := subset.Check(&header, p.TypesInfo, p.FileSet)
	for _, d := range ds {
		pos := p.FileSet.PositionFor(d.Pos, false)
		c := Condition{Key: Key{p.Path, f.Decl.Name.Name, pos.Filename, pos.Offset}, Directive: d, Position: pos}
		expr, err := contract.Parse(d.Expr, d.ExprPos, p.FileSet)
		if err == nil && issue == nil {
			c.Checked, err = contract.Check(expr, contract.Directive(d.Kind), f.Signature, p.FileSet)
		}
		if err != nil {
			problem := Diagnostic{p.Path, pos, err.Error()}
			if e, ok := err.(*contract.Invalid); ok {
				problem.Position, problem.Message = e.Pos, e.Msg
			}
			f.Diagnostics = append(f.Diagnostics, problem)
			continue
		}
		if d.Kind == directive.Requires {
			f.Requires = append(f.Requires, c)
		} else {
			f.Goals = append(f.Goals, c)
		}
	}
	if len(f.Diagnostics) > 0 {
		f.Status = Invalid
		f.Requires, f.Goals = nil, nil
		return
	}
	var call *ast.Ident
	if issue == nil {
		issue = subset.Check(f.Decl, p.TypesInfo, p.FileSet)
	} else {
		call = subset.FirstSelectorCall(f.Decl.Body, p.TypesInfo)
	}
	if issue != nil {
		f.Status = Unknown
		f.Diagnostics = []Diagnostic{{p.Path, issue.Position, issue.Reason}}
		if call != nil {
			f.Diagnostics = append(f.Diagnostics, Diagnostic{p.Path, p.FileSet.PositionFor(call.Pos(), false),
				"вызов " + call.Name + " не поддерживается. Проверка типов контракта пропущена"})
		}
		return
	}
	f.Status = Ready
}
