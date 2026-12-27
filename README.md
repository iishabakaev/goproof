# GoProof

[![GoProof CI](https://github.com/iishabakaev/goproof/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/iishabakaev/goproof/actions/workflows/ci.yml)
[![Documentation checks](https://github.com/iishabakaev/goproof/actions/workflows/site.yml/badge.svg?branch=main)](https://github.com/iishabakaev/goproof/actions/workflows/site.yml)

GoProof is a static verifier for a subset of Go. Write a contract in
`//proof:` comments and check it with the [Go library](docs/guide/library.md),
the CLI or the [golangci-lint plugin](docs/guide/golangci-lint.md).
GoProof uses Z3 to check every allowed input on the selected target.
For a confirmed violation it shows the input, branch decisions and
either the offending result or the operation that failed.

[Install](#install-the-cli) ·
[Go API](#use-as-a-go-library) ·
[Quickstart](docs/guide/quickstart.md) ·
[AudioPlan](docs/guide/audioplan.md) ·
[CLI reference](docs/guide/cli.md) ·
[Documentation site](https://iishabakaev.github.io/goproof/) ·
[Changelog](CHANGELOG.md) ·
[Contributing](CONTRIBUTING.md)

## Install the CLI

Both builds need Go 1.26 or later to load your packages.

**Without a separate Z3 installation**, use the
[single-file bundle](https://github.com/iishabakaev/goproof/releases/tag/v1.1.0)
for [your platform](docs/guide/quickstart.md#single-file-cli-with-z3).
It includes Z3 5.4.1 and works offline with locally available Go
dependencies. Try the [Allocate example](examples/allocate/README.md) or run
the file from your module root. For example, on an Apple Silicon Mac
run `./goproof-darwin-arm64 ./...`.

**With Z3 already on `PATH`**, install the smaller CLI from any directory.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

The `go install` build looks up `z3` on `PATH`. If you need Z3, use
[`brew install z3`](https://formulae.brew.sh/formula/z3) on macOS or
follow the [setup guide](docs/guide/quickstart.md#1-set-up-go-and-z3).
Put both `z3` and your Go binary directory (`go env GOBIN`, normally
`$(go env GOPATH)/bin` when unset) on `PATH`.

Run this in your own Go module with [annotated functions](docs/guide/contracts.md).

```sh
goproof ./...
```

For a single run with an existing Z3 installation, use this in the same module.

```sh
go run github.com/iishabakaev/goproof/cmd/goproof@latest ./...
```

Both `go install` and `go run` with `@latest` work without a checkout
or a GoProof dependency in your `go.mod`. For CI, pin a published
version and use the installed binary to preserve
[exit codes](docs/guide/cli.md#exit-codes).

## Run golangci-lint with Z3 included

The [custom linter](docs/guide/golangci-lint.md#run-the-bundled-linter)
includes GoProof and Z3. Use the binary for your machine and the
[example settings](examples/golangci-lint/.golangci.yml). On Apple
Silicon, run `./custom-gcl-darwin-arm64 run ./...` in your module.
With Z3 already installed, you can also build from the
[published plugin](docs/guide/golangci-lint.md#use-the-published-module).

## What can GoProof catch?

[`Allocate`](examples/allocate/allocate.go) should grant a request in full
if it fits and leave usage unchanged otherwise. A range check alone would
let the function reject every request. The last two `ensures` lines
specify what each branch must return.

```go
//proof:requires used >= 0
//proof:requires limit >= used
//proof:requires amount >= 0
//proof:ensures result <= limit
//proof:ensures result >= used
//proof:ensures amount > limit-used || result == used+amount
//proof:ensures amount <= limit-used || result == used
func Allocate(used, limit, amount int) (result int) {
	if amount > limit-used {
		return used
	}

	return used + amount
}
```

With 8 of 10 units used, a request for 2 fits exactly. A request for 5
must leave usage at 8. If the rejection branch returns `used + amount`,
GoProof can show why the result exceeds the quota.

```text
allocate.go:14:3: Violated allocate.Allocate
  allocate.go:8:1: result <= limit
  used=8 limit=10 amount=5
  amount > limit-used: true
  result=13
```

The return at `14:3` breaks the condition at `8:1`. This excerpt uses
shortened paths. The [quickstart](docs/guide/quickstart.md#4-replay-one-failure)
shows how to reproduce this exact input in a Go test.

For a function with two results, try [AudioPlan](docs/guide/audioplan.md).
Check that a plan measures samples after resampling and before padding.
Then swap two operations and use the counterexample to find the faulty
assignment. The [example](examples/audioplan/plan.go) needs no encoder.

## Build and check Allocate

With either build available as `goproof` on `PATH`, try the example
from a POSIX shell. Go downloads the example into the module cache if
needed. The subshell leaves your working directory unchanged.

```sh
# check allocate exit=0 expect=proven4
go mod download github.com/iishabakaev/goproof@latest
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
(cd "$src" && goproof ./examples/allocate)
```

The original function has three preconditions and four proven goals.
The command exits **0** and ends with this summary.

```text
summary: Proven functions=1 open=0 incomplete=false
```

The [quickstart](docs/guide/quickstart.md) shows how to break and fix a
copy of the example. For unpublished changes, see
[testing a working copy](CONTRIBUTING.md#test-a-working-copy).

## Use as a Go library

The [Go API](docs/guide/library.md) works without the CLI.
Use the [Go module with Z3](docs/guide/library.md#build-z3-into-your-application)
to ship a single application binary. The same calls work with external
Z3 through `go get github.com/iishabakaev/goproof@v1.1.0`.
If you use the report types, see [upgrading from v1.0.0](docs/guide/library.md#upgrading-from-v100).

```go
doc, err := goproof.Check(ctx, goproof.Config{}, "./...")
if err != nil {
	return err
}
if !doc.Proven() {
	return fmt.Errorf("GoProof: %s (%d open goals)", doc.Status, doc.Counts.Open)
}
```

The [example application](docs/guide/library.md#try-it-in-a-separate-module)
shows how to save diagnostics and counterexamples in the
[JSON v1 format](docs/guide/cli.md#json-reports). A nil error means a
report is available. Always check the proof result.

## What a proof covers

- Each `requires` limits the inputs. Each `ensures` requires a safe return
  and a true postcondition. Use `//proof:safe` on its own to check for
  failures such as reading an empty slice without specifying a result.
- In v1.1.0 the [supported subset](docs/guide/contracts.md#expressions-and-go-bodies)
  includes strings, defined types, structs, multiple named results,
  assignments, pointer and slice reads, and some local `[]int` fills.
  GoProof checks preconditions at supported direct calls to proven
  helpers in the same package. Other callers must enforce them separately.
- Go code uses the target's 32- or 64-bit `int`. Contract arithmetic is
  exact. [Changing the guard](docs/guide/contracts.md#overflow-on-two-targets)
  to `used+amount > limit` can introduce an overflow before the comparison.
- A successful analysis requires at least one goal and every goal proven.
  Unannotated functions are `Skipped`. Removing a goal can still leave a
  successful run, so review the [proof scope](docs/guide/cli.md#compare-proof-scope).
  When JSON lacks a type or constant definition, review it in the source.

## User guide

Browse the [full guide](docs/guide/README.md) or jump to a task.

| Task | Guide |
| --- | --- |
| Check a function in your own package | [Write a contract](docs/guide/contracts.md) |
| Practice access rules, quotas and group booking | [Eleven worked examples](docs/guide/examples.md) |
| Separate planning from encoder I/O | [Verify an AudioPlan](docs/guide/audioplan.md) |
| Embed the verifier in a Go application | [Go API and examples](docs/guide/library.md) |
| Reproduce a failure and test the fix | [Break and fix Allocate](docs/guide/quickstart.md#3-break-the-rejection-branch) |
| Check multiple targets or diagnose a failed run | [CLI flags and exit codes](docs/guide/cli.md) |
| Detect deleted goals in CI | [Compare JSON reports](docs/guide/cli.md#compare-proof-scope) |
| See diagnostics during linting | [golangci-lint plugin](docs/guide/golangci-lint.md) |

## Contributing

[Report a bug](https://github.com/iishabakaev/goproof/issues) or see the
[contributor guide](CONTRIBUTING.md) for the code layout, local checks and
pull request workflow. For sensitive issues, follow the
[security policy](SECURITY.md).

## License

GoProof is available under the [MIT License](LICENSE). Bundles include
[Z3's license](internal/solver/Z3-LICENSE.txt). The custom linter also
includes [golangci-lint](https://github.com/golangci/golangci-lint/blob/v2.16.0/LICENSE).
