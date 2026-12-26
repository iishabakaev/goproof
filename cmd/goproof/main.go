package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/iishabakaev/goproof/internal/check"
	"github.com/iishabakaev/goproof/internal/loader"
	"github.com/iishabakaev/goproof/internal/report"
	"github.com/iishabakaev/goproof/internal/solver"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "-compare" {
		return compareFiles(args[1:], stdout, stderr)
	}
	flags := flag.NewFlagSet("goproof", flag.ContinueOnError)
	flags.SetOutput(stderr)
	timeout := flags.Duration("timeout", check.DefaultTimeout, "time budget per function (e.g. 5s, 2m); zero expires immediately")
	version := flags.Bool("version", false, "print the GoProof version and exit")
	var license bool
	if solver.BundledVersion != "" {
		flags.BoolVar(&license, "z3-license", false, "print the bundled Z3 license and exit")
	}
	tags := flags.String("tags", "", "comma-separated Go build tags")
	jsonOutput := flags.Bool("json", false, "write one JSON v1 analysis report to stdout")
	flags.Usage = func() {}
	if err := flags.Parse(args); err == flag.ErrHelp {
		fmt.Fprintln(stdout, "Usage: goproof [flags] [package-pattern ...]")
		fmt.Fprintln(stdout, "       goproof -compare BASE.json HEAD.json")
		fmt.Fprintf(stdout, "Check contracts in Go packages (default .) using %s.\n", solver.Description())
		fmt.Fprintln(stdout, "Target build: GOOS, GOARCH, CGO_ENABLED and GOFLAGS from the Go environment.")
		fmt.Fprintln(stdout, "Example: goproof ./...")
		flags.SetOutput(stdout)
		flags.PrintDefaults()
		return 0
	} else if err != nil {
		return 3
	}
	if license {
		if flags.NFlag() != 1 || flags.NArg() != 0 {
			fmt.Fprintln(stderr, "Usage: goproof -z3-license")
			return 3
		}
		if _, err := io.WriteString(stdout, solver.Z3License); err != nil {
			fmt.Fprintln(stderr, "goproof:", err)
			return 3
		}
		return 0
	}
	if *version {
		if flags.NFlag() != 1 || flags.NArg() != 0 {
			fmt.Fprintln(stderr, "Usage: goproof -version")
			return 3
		}
		v := check.Version()
		if solver.BundledVersion != "" {
			v += " (" + solver.Description() + ")"
		}
		if _, err := fmt.Fprintln(stdout, "goproof", v); err != nil {
			fmt.Fprintln(stderr, "goproof:", err)
			return 3
		}
		return 0
	}
	if *timeout < 0 {
		fmt.Fprintln(stderr, "goproof: -timeout must be nonnegative")
		return 3
	}

	var cfg loader.Config
	if *tags != "" {
		cfg.Tags = strings.Split(*tags, ",")
	}
	summary, info, err := check.Run(context.Background(), cfg, *timeout, flags.Args()...)
	if err != nil {
		fmt.Fprintln(stderr, "goproof:", err)
		return 3
	}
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

func compareFiles(args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || strings.HasPrefix(args[0], "-") || strings.HasPrefix(args[1], "-") {
		fmt.Fprintln(stderr, "Usage: goproof -compare BASE.json HEAD.json")
		return 3
	}
	base, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintln(stderr, "goproof: BASE:", err)
		return 3
	}
	head, err := os.ReadFile(args[1])
	if err != nil {
		fmt.Fprintln(stderr, "goproof: HEAD:", err)
		return 3
	}
	message, code := report.Compare(base, head)
	if code == 3 {
		fmt.Fprint(stderr, "goproof: ", message)
		return 3
	}
	if n, err := io.WriteString(stdout, message); err != nil || n != len(message) {
		if err == nil {
			err = io.ErrShortWrite
		}
		fmt.Fprintln(stderr, "goproof:", err)
		return 3
	}
	return code
}
