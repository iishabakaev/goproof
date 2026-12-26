# Use GoProof from Go

Import `github.com/iishabakaev/goproof` to check packages in a Go test,
editor or build tool. The library uses the same verifier as the CLI.
Both `goproof.Check` and `goproof.NewAnalyzer` can use a copy of Z3
embedded in your executable. The regular Go module uses `z3` on `PATH`.
Both builds need the Go toolchain to load packages.

## Build Z3 into your application

Download `goproof-go-<os>-<arch>.zip` from
[GoProof v1.0.0](https://github.com/iishabakaev/goproof/releases/tag/v1.0.0)
for the machine that will **run** your program. Each archive contains
the GoProof module, examples and a single native Z3 5.4.1.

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
module. To pin the first stable release, replace `@latest` with `@v1.0.0`.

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

A nil error means you have a report. `doc.Proven()` requires a complete
run with at least one goal and every goal proven. A failed build, a
missing solver, an invalid contract or an unsupported function can all
produce a report. Check `doc.Status` and the diagnostics at run, package,
function and goal level. See [all outcomes](cli.md#find-the-cause-of-a-result).

Counting goals catches deletions. To detect a changed precondition or a
replacement goal, save the report with `encoding/json` and
[compare the proof scope](cli.md#compare-proof-scope).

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
[JSON v1](cli.md#json-reports). After checking `err`, inspect each
goal's witnesses to print both source locations.

```go
for _, pkg := range doc.Packages {
	for _, fn := range pkg.Functions {
		for _, goal := range fn.Goals {
			for _, w := range goal.Witnesses {
				fmt.Printf("%s.%s: %s:%d:%d violates %q at %s:%d:%d\n",
					pkg.Path, fn.Name, w.ReturnPos.File, w.ReturnPos.Line,
					w.ReturnPos.Byte, goal.Expr, goal.Pos.File,
					goal.Pos.Line, goal.Pos.Byte)
				fmt.Println(w.Inputs, w.Branches, w.Result)
			}
		}
	}
}
```

Line and byte columns start at one. Integer inputs and results are signed
decimal strings, including 64-bit values. Boolean values are Go `bool`s.
An empty witness list can also mean the verifier could not finish.

## Integrate with go/analysis

Use `goproof.NewAnalyzer(goproof.DefaultTimeout)` in a driver that accepts
`*analysis.Analyzer`. The [vet tool example](../../cmd/goproof/testdata/vettool/main.go)
shows the complete setup. The constructor takes a literal per-function
budget, so passing zero expires immediately. A driver may filter
diagnostics or check a package with no contracts. Use `Check` when you
need a positive proof result.
