# Use GoProof from Go

Import `github.com/iishabakaev/goproof` to check packages in a Go test,
editor or build tool. The library uses the same verifier as the CLI.
Both `goproof.Check` and `goproof.NewAnalyzer` can use a copy of Z3
embedded in your executable. The regular Go module uses `z3` on `PATH`.
Both builds need the Go toolchain to load packages.

## Build Z3 into your application

Download `goproof-go-<os>-<arch>.zip` from
[GoProof v1.1.0](https://github.com/iishabakaev/goproof/releases/tag/v1.1.0)
for the machine that will **run** your program. Each archive contains
the GoProof module, `examples/check`, `examples/allocate` and a single
native Z3 5.4.1. Use the regular Go module for the full set of examples.

To try it, put the archive in an empty directory outside a Go workspace.
Run the included example in a POSIX shell.

```sh
src="goproof-go-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
unzip "$src.zip"
(cd "$src" && go run ./examples/check ./examples/allocate)
```

Expect `Proven (4 goals)`. To build an independent application with
the same import path and no extra flags, continue in the same shell.

```sh
mkdir -p consumer/allocate
cd consumer
go mod init example.org/consumer
cp "../$src/examples/check/main.go" .
cp "../$src/examples/allocate/allocate.go" allocate/
go mod edit -replace=github.com/iishabakaev/goproof="../$src"
go get github.com/iishabakaev/goproof@v0.0.0
go build -o check .
./check ./allocate
```

You can copy just `check` to another machine
with the same [host requirements](quickstart.md#single-file-cli-with-z3).
It includes the solver and needs no GoProof installation.

In an existing application, use only the `go mod edit` and `go get`
commands above. Adjust the path to the unpacked directory.
The [local replacement](https://go.dev/ref/mod#go-mod-file-replace)
must be available at build time. Keep it local to your application.
`v0.0.0` is a placeholder for the replacement. No tag or import change
is needed. Rebuild the program to update Z3.

## Use an external Z3

To check packages with an existing Z3 installation, run these commands
in your project. They leave your module dependencies unchanged.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

### Add the Go dependency

The library works without the CLI. Run these commands in your application
module. To pin this version, replace `@latest` with `@v1.1.0`.

```sh
go get github.com/iishabakaev/goproof@latest
go doc github.com/iishabakaev/goproof.Check
```

## Try it in a separate module

For a disposable example, start in an empty directory outside a Go workspace.
The [sample program](../../examples/check/main.go) runs a check and
prints the full JSON report to stderr if the proof fails. The commands
copy it from the version selected by the new module.

```sh
# check embed exit=0 expect=api-proven
mkdir -p consumer/allocate
(
    cd consumer
    go mod init example.org/consumer
    go get github.com/iishabakaev/goproof@latest
    src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof)
    cp "$src/examples/check/main.go" .
    cp "$src/examples/allocate/allocate.go" allocate/
    go build -o check .
    ./check ./allocate
)
```

Expect `Proven (4 goals)` and exit code 0. Now run the program on its own
package, which has no contracts. It prints `NoTargets (0 goals)` and exits
with code 1.

```sh
# check empty-selection exit=1 expect=api-empty
(cd consumer && ./check . 2>report.json)
```

This application uses one failure code for all unproven runs. The
[CLI exit codes](cli.md#exit-codes) distinguish more outcomes.

### Try unpublished changes

If you are developing GoProof, run `go run ./examples/check ./examples/allocate`
from the repository root. To try the same local API in a separate module,
replace the `go get` line in the example with the commands below. Set
`GOPROOF_DIR` to the absolute path of your working copy. Keep the
`replace` directive local to this test module.

```sh
go mod edit -replace=github.com/iishabakaev/goproof="$GOPROOF_DIR"
go get github.com/iishabakaev/goproof@v0.0.0
```

## Require a proof

In a Go test, use the test context to cancel the whole check. Pass a Go
package pattern relative to the test's working directory. With no patterns,
`Check` checks the current package. Try this in `consumer/main_test.go`.

```go
package main

import (
	"testing"

	"github.com/iishabakaev/goproof"
)

func TestQuota(t *testing.T) {
	doc, err := goproof.Check(t.Context(), goproof.Config{}, "./allocate")
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Proven() || doc.Counts.Goals != 4 {
		t.Fatalf("unexpected proof scope or result: %+v", doc)
	}
}
```

<!-- # check quota-test exit=0 expect=quota-test -->
```sh
(cd consumer && go test -count=1 -v .)
```

A nil error means you have a report. `doc.Proven()` requires a complete
run with at least one goal and every goal proven. A failed build, a
missing solver, an invalid contract or an unsupported function can all
produce a report. Check `doc.Status` and the diagnostics at run, package,
function and goal level. See [all outcomes](cli.md#find-the-cause-of-a-result).

Counting goals catches a drop in coverage. To detect a changed
precondition or a replacement goal, keep the original reports for
[scope comparison](cli.md#compare-proof-scope) and check the
[limits of offline comparison](cli.md#which-reports-can-be-compared).

## Choose a target and timeout

The zero value of `goproof.Config` inherits the current directory and Go
environment. `Timeout` defaults to 30 seconds per function. A timeout
leaves unfinished goals `Unknown`. A negative timeout or cancellation
of the caller's context returns an error.

```go
cfg := goproof.Config{
	Dir:     "/path/to/module",
	Env:     append(os.Environ(), "GOOS=linux", "GOARCH=386", "CGO_ENABLED=0"),
	Tags:    []string{"demo"},
	Timeout: time.Minute,
}
doc, err := goproof.Check(ctx, cfg, "./...")
```

`Env` replaces the environment for Go commands. The example uses
`os.Environ()` to preserve the rest. The process locates `go` on its own
`PATH`. Only the external build looks up `z3` there. The bundled build
always uses the solver for the host, even when checking a different
target. A nonempty `Tags` overrides tags from `GOFLAGS`.
The [file selection rules](cli.md#select-packages-and-a-target) also apply
to the library.

## Read a counterexample

The [report package](../../report/report.go) defines the types for
[JSON v1](cli.md#json-reports). A witness can describe a panic in the
body, an unsafe operation in a postcondition or a wrong result.
To see all three, continue in the directory containing `consumer`.

<!-- # check prepare-reader exit=0 expect=ok -->
```sh
mkdir consumer/probe consumer/reader
```

Save these deliberately broken examples in `consumer/probe/probe.go`.

```go
package probe

//proof:safe
func Value(p *int) (r int) { return *p }

//proof:ensures ok == (s[0] > 0)
func Positive(s []int) (ok bool) {
	return len(s) > 0 && s[0] > 0
}

//proof:ensures r == 1
func One() (r int) { return 0 }
```

Save this reader as `consumer/reader/main.go`. Use `goal.Kind` to
identify a safety goal and `w.Failure.Phase` to tell whether the
function returned. Positions use one-based line and byte columns.

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/iishabakaev/goproof"
	"github.com/iishabakaev/goproof/report"
)

func at(p report.Position) string {
	return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Byte)
}

func main() {
	doc, err := goproof.Check(context.Background(), goproof.Config{}, "./probe")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(doc.Status)
	for _, pkg := range doc.Packages {
		for _, fn := range pkg.Functions {
			for _, goal := range fn.Goals {
				label := goal.Expr
				if goal.Kind == "safe" {
					label = "safe"
				}
				for _, w := range goal.Witnesses {
					fmt.Println(fn.Name, label, at(goal.Pos))
					fmt.Println("inputs", w.Inputs, "branches", w.Branches)
					if f := w.Failure; f != nil {
						fmt.Println(f.Phase, f.Kind, at(f.Pos))
						if f.Phase == "body" {
							continue
						}
					}
					fmt.Println("return", w.Result, at(w.ReturnPos))
				}
			}
		}
	}
}
```

<!-- # check read-witnesses exit=0 expect=read-witnesses -->
```sh
gofmt -w consumer/probe/probe.go
(cd consumer && go run ./reader)
```

The reader exits 0 after printing `Violated` and the witnesses.
`Value` fails at `*p` with `nilDereference` and has no return.
`Positive` safely returns `false` for an empty slice but its postcondition
reads `s[0]`. `One` returns `0` and breaks the equality without an unsafe
operation. An empty witness list alone cannot establish success.

## Upgrading from v1.0.0

The schema number stays at 1. Update strict readers before consuming
new reports. A v1.0.0 decoder with `DisallowUnknownFields` can reject
them. A permissive reader can silently drop data when writing them back.
Keep the original CLI files for [comparison](cli.md#which-reports-can-be-compared).

Use keyed literals such as `report.Goal{Kind: "safe"}`. Positional
literals for these four exported types can fail to compile after the
upgrade.

| Go type | New fields and JSON keys |
| --- | --- |
| `report.Function` | `ExternalConstants` (`externalConstants`) marks a directive that needs a package constant. `BuiltinBooleans` (`builtinBooleans`) confirms use of predeclared `true` or `false` in a contract without such dependencies. |
| `report.Signature` | `Results` (`results`) lists two or more results in order. A single result still uses `Result` (`result`). |
| `report.Goal` | `Kind` (`kind`) is `"safe"` for safety goals with empty `Expr`. Ordinary goals keep the zero value and omit the key. |
| `report.Witness` | `Failure` (`failure`) points to the failed operation. A body panic leaves `ReturnPos` zero and `Result` nil in Go. Both keys are absent in JSON. |

For multiple results, `Witness.Result` is a `[]any` in signature order.
See [results and failures](cli.md#results-and-failures) for structs,
sparse slices and decoding Go strings with `strconv.Unquote`.

## Integrate with go/analysis

Use `goproof.NewAnalyzer(goproof.DefaultTimeout)` in a driver that accepts
`*analysis.Analyzer`. The [vet tool example](../../cmd/goproof/testdata/vettool/main.go)
shows the complete setup. The constructor takes a literal per-function
budget, so passing zero expires immediately. Supply the source reader,
diagnostic callback and complete type information, including file scopes
for imports and selections for field reads. If the driver includes
test files, GoProof type-checks the non-test files separately using
the driver's imports and target sizes. It reports an error if it
cannot recover the selected package. A driver may filter
diagnostics or check a package with no contracts. Use `Check` when you
need a positive proof result.
