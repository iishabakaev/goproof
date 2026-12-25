// Package loader loads the Go sources selected by a target build.
package loader

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os/exec"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"
)

type Config struct {
	Dir  string
	Env  []string // Complete command environment, or nil to inherit.
	Tags []string // Explicit -tags, overriding any in GOFLAGS.
}

type Build struct {
	GoVersion, GOOS, GOARCH, GOFLAGS string
	Cgo                              bool
	Tags, Patterns                   []string
	IntBits                          int
}

type File struct {
	Name   string
	Source []byte
	AST    *ast.File
}

type Package struct {
	Path       string
	Selected   []string // Original Go files, even when loading failed.
	Files      []File
	FileSet    *token.FileSet
	TypesInfo  *types.Info
	TypesSizes types.Sizes
	Errors     []error
}

type Result struct {
	Build    Build
	Packages []Package
	Errors   []error // Driver errors. Also check each Package.Errors.
}

// Incomplete means the report must include Error, even with no targets.
func (r Result) Incomplete() bool {
	if len(r.Errors) > 0 {
		return true
	}
	for _, p := range r.Packages {
		if len(p.Errors) > 0 {
			return true
		}
	}
	return false
}

// Load returns only roots. Skip packages with errors when collecting targets.
func Load(ctx context.Context, c Config, patterns ...string) Result {
	if len(patterns) == 0 {
		patterns = []string{"."}
	}
	r := Result{Build: Build{Tags: c.Tags, Patterns: patterns}}
	cmd := exec.CommandContext(ctx, "go", "env", "-json", "GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS")
	cmd.Dir, cmd.Env = c.Dir, c.Env
	out, err := cmd.Output()
	if err != nil {
		r.Errors = []error{fmt.Errorf("go env: %w", err)}
		return r
	}
	var env struct{ GOVERSION, GOOS, GOARCH, CGO_ENABLED, GOFLAGS string }
	if err = json.Unmarshal(out, &env); err != nil {
		r.Errors = []error{fmt.Errorf("go env: %w", err)}
		return r
	}
	r.Build.GoVersion, r.Build.GOOS, r.Build.GOARCH = env.GOVERSION, env.GOOS, env.GOARCH
	r.Build.Cgo, r.Build.GOFLAGS = env.CGO_ENABLED == "1", env.GOFLAGS

	// ParseFile may run concurrently. Keep the exact bytes used for each tree.
	var sources sync.Map
	cfg := &packages.Config{Context: ctx, Dir: c.Dir, Env: c.Env, Mode: packages.LoadSyntax,
		ParseFile: func(fs *token.FileSet, name string, src []byte) (*ast.File, error) {
			f, err := parser.ParseFile(fs, name, src, parser.ParseComments|parser.SkipObjectResolution)
			if err == nil {
				sources.Store(f, src)
			}
			return f, err
		}}
	if len(c.Tags) > 0 {
		cfg.BuildFlags = []string{"-tags=" + strings.Join(c.Tags, ",")}
	}
	roots, err := packages.Load(cfg, patterns...)
	if err != nil {
		r.Errors = append(r.Errors, err)
	}
	for _, root := range roots {
		p := collect(root, &sources)
		if p.TypesSizes != nil {
			bits := int(8 * p.TypesSizes.Sizeof(types.Typ[types.Int]))
			if bits != 32 && bits != 64 || r.Build.IntBits != 0 && r.Build.IntBits != bits {
				p.Errors = append(p.Errors, fmt.Errorf("unexpected int width %d", bits))
			} else {
				r.Build.IntBits = bits
			}
		}
		r.Packages = append(r.Packages, p)
	}
	return r
}

func collect(root *packages.Package, sources *sync.Map) Package {
	p := Package{Path: root.PkgPath, Selected: root.GoFiles, FileSet: root.Fset, TypesInfo: root.TypesInfo, TypesSizes: root.TypesSizes}
	for _, err := range root.Errors {
		p.Errors = append(p.Errors, err)
	}
	if len(p.Errors) > 0 {
		return p
	}
	if root.IllTyped || p.FileSet == nil || p.TypesInfo == nil || p.TypesSizes == nil {
		p.Errors = []error{fmt.Errorf("%s: incomplete type information", root.ID)}
		return p
	}
	// cgo can replace originals with generated files. Never attribute a
	// transformed tree to an original via adjusted //line positions.
	trees := make(map[string]*ast.File)
	for _, f := range root.Syntax {
		name := p.FileSet.PositionFor(f.Pos(), false).Filename
		trees[name] = f
	}
	for _, name := range p.Selected {
		f := trees[name]
		src, ok := sources.Load(f)
		if !ok || strings.HasSuffix(name, "_test.go") {
			p.Errors = append(p.Errors, fmt.Errorf("%s: cannot match selected source to a non-test typed tree", name))
			continue
		}
		p.Files = append(p.Files, File{Name: name, Source: src.([]byte), AST: f})
	}
	return p
}
