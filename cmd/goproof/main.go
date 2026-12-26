package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/internal/targets"
	"github.com/iishabakaev/goproof/internal/verify"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("goproof", flag.ContinueOnError)
	flags.SetOutput(stderr)
	timeout := flags.Duration("timeout", 30*time.Second, "time budget per function (e.g. 5s, 2m); zero expires immediately")
	tags := flags.String("tags", "", "comma-separated Go build tags")
	jsonOutput := flags.Bool("json", false, "write one JSON v1 analysis report to stdout")
	flags.Usage = func() {}
	if err := flags.Parse(args); err == flag.ErrHelp {
		fmt.Fprintln(stdout, "Usage: goproof [flags] [package-pattern ...]")
		fmt.Fprintln(stdout, "Check contracts in Go packages (default .) using z3 from PATH.")
		fmt.Fprintln(stdout, "Target build: GOOS, GOARCH, CGO_ENABLED and GOFLAGS from the Go environment.")
		fmt.Fprintln(stdout, "Example: goproof ./...")
		flags.SetOutput(stdout)
		flags.PrintDefaults()
		return 0
	} else if err != nil {
		return 3
	}
	if *timeout < 0 {
		fmt.Fprintln(stderr, "goproof: -timeout must be nonnegative")
		return 3
	}

	var cfg loader.Config
	if *tags != "" {
		cfg.Tags = strings.Split(*tags, ",")
	}
	ctx := context.Background()
	input := targets.Collect(loader.Load(ctx, cfg, flags.Args()...))
	var results []verify.Result
	for _, f := range input.Functions {
		if f.Status == targets.Ready {
			results = append(results, verify.Check(ctx, f, *timeout, nil))
		}
	}
	summary := report.Summarize(input, results)
	info := report.Run{
		GoProofVersion: version(), Solver: "z3", Parameters: []string{"-in", "-smt2"}, Budget: *timeout,
	}
	var err error
	if *jsonOutput {
		err = report.WriteJSON(stdout, summary, info)
	} else {
		_, err = io.WriteString(stdout, report.Text(summary, info))
	}
	if err != nil {
		fmt.Fprintln(stderr, "goproof:", err)
		return 3
	}
	return summary.ExitCode()
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}
