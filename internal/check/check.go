// Package check runs the common package verification pipeline for the CLI and Go API.
package check

import (
	"context"
	"runtime/debug"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/internal/solver"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
)

const DefaultTimeout = 30 * time.Second

// Run uses timeout literally, including the CLI's explicit zero budget.
func Run(ctx context.Context, cfg loader.Config, timeout time.Duration, patterns ...string) (report.Summary, report.Run, error) {
	ctx, release, err := solver.Prepare(ctx)
	if err != nil {
		return report.Summary{}, report.Run{}, err
	}
	defer release()
	input := targets.Collect(loader.Load(ctx, cfg, patterns...))
	results := verify.CheckAll(ctx, input.Functions, timeout, nil)
	return report.Summarize(input, results), report.Run{
		GoProofVersion: Version(), Solver: "z3", Parameters: []string{"-in", "-smt2"}, Budget: timeout,
	}, nil
}

// Version identifies GoProof even when the main module is a different tool.
func Version() string {
	if bundleVersion != "" {
		return bundleVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return moduleVersion(info)
	}
	return "(devel)"
}

func moduleVersion(info *debug.BuildInfo) string {
	const path = "github.com/iishabakaev/goproof"
	mod := &info.Main
	if mod.Path != path {
		for _, dep := range info.Deps {
			if dep.Path == path {
				mod = dep
				break
			}
		}
	}
	if mod.Path == path {
		if mod.Replace != nil {
			mod = mod.Replace
		}
		if mod.Version != "" {
			return mod.Version
		}
	}
	return "(devel)"
}
