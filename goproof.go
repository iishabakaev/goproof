// Package goproof verifies //proof: contracts in Go packages.
//
// [Check] loads the selected build using the Go toolchain and checks each
// annotated function with Z3. The Go toolchain must be on PATH. The
// platform-specific module includes Z3. Standard builds use z3 on PATH.
// The verifier models Go int operations at the target width and evaluates
// contract arithmetic exactly. Supported scalar values include int, bool,
// string and defined types with those underlying types. Supported structures
// are copied by value. Contracts refer to parameters at entry and to the
// named results at return, even after assignments in the body. String
// equality is byte-for-byte. In checked bodies, direct calls to proven pure
// functions in the same package must satisfy the callee's preconditions.
// Calls from unchecked code are outside the proof.
//
// Use [report.Document.Proven] to require at least one goal and a complete
// proof. Use [NewAnalyzer] for diagnostics in a go/analysis driver.
package goproof

import (
	"context"
	"errors"
	"time"

	"golang.org/x/tools/go/analysis"

	"github.com/iishabakaev/goproof/internal/analyzer"
	"github.com/iishabakaev/goproof/internal/check"
	"github.com/iishabakaev/goproof/internal/loader"
	records "github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/report"
)

// DefaultTimeout is the default time budget of 30 seconds per function.
const DefaultTimeout = check.DefaultTimeout

// Config selects a target build and verification budget. The zero value
// checks the current build with [DefaultTimeout].
type Config struct {
	// Dir is the working directory for Go commands. Empty means the current directory.
	Dir string
	// Env is the complete environment for Go commands. Nil inherits the process
	// environment. To override a target, append entries to os.Environ().
	Env []string
	// Tags specifies build tags. A nonempty list overrides tags from GOFLAGS.
	Tags []string
	// Timeout limits each function separately. Zero selects DefaultTimeout.
	Timeout time.Duration
}

// Check verifies the packages matched by the Go package patterns (default ".").
// It excludes test files and dependencies that the patterns do not select.
//
// A nil error means a report is available. Contract violations, unsupported
// code, per-function timeouts, build errors and solver failures are recorded
// in the report. Check returns an error for an invalid timeout, cancellation
// of the whole call, failure to unpack bundled Z3 or failure to construct
// the report.
func Check(ctx context.Context, cfg Config, patterns ...string) (report.Document, error) {
	if err := ctx.Err(); err != nil {
		return report.Document{}, err
	}
	if cfg.Timeout < 0 {
		return report.Document{}, errors.New("goproof: Timeout must be nonnegative")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = DefaultTimeout
	}
	build := loader.Config{Dir: cfg.Dir, Env: cfg.Env, Tags: cfg.Tags}
	summary, run, err := check.Run(ctx, build, cfg.Timeout, patterns...)
	if err != nil {
		return report.Document{}, err
	}
	if err := ctx.Err(); err != nil {
		return report.Document{}, err
	}
	return records.Snapshot(summary, run)
}

// NewAnalyzer returns an independent go/analysis analyzer with a per-function
// time budget. Pass [DefaultTimeout] for the usual budget. A nonpositive
// budget expires immediately. Drivers may suppress diagnostics and packages
// without contracts produce none. Include the driver's source reader,
// diagnostic callback and type information, including file scopes for
// imports and selections for field access. Use [Check] to require a proof.
func NewAnalyzer(budget time.Duration) *analysis.Analyzer {
	return analyzer.New(budget, nil)
}
