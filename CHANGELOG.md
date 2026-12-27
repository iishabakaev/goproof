# Changelog

## v1.1.0

GoProof now checks functions that return several values, call other
verified functions and read or fill slices. Try the
[eleven contract exercises](docs/guide/examples.md) or
[verify an AudioPlan](docs/guide/audioplan.md) and see what happens
when two operations run in the wrong order.

### Install

Use Go 1.26 or later. With `z3` on `PATH`, run these commands in a
module with contracts.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@v1.1.0
goproof ./...
```

For Z3 5.4.1 included, choose the [CLI](docs/guide/quickstart.md#single-file-cli-with-z3),
[Go module archive](docs/guide/library.md#build-z3-into-your-application)
or [custom golangci-lint v2.16.0](docs/guide/golangci-lint.md#run-the-bundled-linter)
for the host running the tool. Use `SHA256SUMS` to check downloads.

### What changed

- Write [contracts](docs/guide/contracts.md#expressions-and-go-bodies)
  over strings, defined types, direct struct fields and scalar constants.
  Use locals, assignments and multiple named results. Directives see
  parameter values at entry, even after reassignment.
- Call proven helpers in the same package. GoProof checks their
  preconditions where the calls execute. An unproven call leaves the
  caller's goals open.
- Check nil dereferences, slice lengths and indices. Use `//proof:safe`
  without a postcondition to check safe return. Every `ensures` also
  requires a safe return.
- Write to a fresh local `[]int` and prove a [full fill loop](docs/guide/contracts.md#local-slices-and-loops)
  by induction. Shared writes, arbitrary loops, methods and external
  effects remain outside the supported subset.
- The analyzer checks non-test files separately when the driver supplies
  test declarations. Offline report comparison rejects unpaired UTF-16
  surrogates and unconfirmed Boolean constant bindings.

### Upgrading from v1.0.0

- Switch positional Go literals to keyed fields for `report.Function`,
  `report.Signature`, `report.Goal` and `report.Witness`. Existing
  positional literals can fail to compile. See the [Go API migration
  guide](docs/guide/library.md#upgrading-from-v100).
- [JSON v1](docs/guide/cli.md#json-reports) adds `externalConstants`,
  `builtinBooleans`, `signature.results`, goal `kind` and witness `failure`.
  Update strict readers. A single result keeps `signature.result`.
  Multiple values use signature order. A body panic omits `returnPos`
  and `result`.
- Keep original JSON from the same CLI for both revisions. Older reports
  with free `true` or `false` can lack binding information. Regenerate
  them from source. [Comparison](docs/guide/cli.md#which-reports-can-be-compared)
  exits 3 when dependencies cannot be reconstructed, even for identical
  reports. Review named types and package constants in the source.

## v1.0.0

GoProof checks `//proof:` contracts on Go functions. It verifies each
return path and replays counterexamples with the target's integer width.

### Choose a download

All builds need Go 1.26 or later to load packages. Choose the OS and
architecture of the machine running the tool. On macOS and Linux,
run `chmod +x` on the downloaded binary.

| Asset | Contents |
| --- | --- |
| `goproof-<os>-<arch>` | Standalone CLI with Z3 |
| `goproof-go-<os>-<arch>.zip` | Go module with Z3 for embedding in an application |
| `custom-gcl-<os>-<arch>` | golangci-lint v2.16.0 with GoProof and Z3 |
| `custom-gcl-source.zip` | Modified linter source, dependencies, licenses and rebuild instructions in `BUILD.md`. Use the matching Go module ZIP alongside it. |
| `SHA256SUMS` and `NOTICES.txt` | Checksums and license notices |

With an existing Z3 installation, install the smaller CLI from any directory.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@v1.0.0
goproof ./...
```

### What's included

- Build a [single-file CLI](docs/guide/quickstart.md#single-file-cli-with-z3)
  with Z3 5.4.1 included for macOS, Linux and Windows on amd64 and arm64.
  Check the embedded solver with `goproof -version` and read its license
  with `goproof -z3-license`.
- Embed Z3 in [Go applications](docs/guide/library.md#build-z3-into-your-application)
  using a platform-specific module archive. Run the
  [bundled linter](docs/guide/golangci-lint.md#run-the-bundled-linter)
  without a separate solver installation.
- Check packages from Go with [`goproof.Check`](docs/guide/library.md)
  and require a complete proof with `report.Document.Proven()`.
- Use `goproof.NewAnalyzer` in a `go/analysis` driver or build the
  [golangci-lint plugin](docs/guide/golangci-lint.md).
- Inspect confirmed counterexamples and per-goal diagnostics in the
  [JSON v1 report](docs/guide/cli.md#json-reports). The Go API and CLI
  produce the same schema.
- [Compare proof scope](docs/guide/cli.md#compare-proof-scope) with
  `goproof -compare` and inspect the tool version with `goproof -version`.

Builds from the regular Go module also need
`z3` on `PATH`. See the
[supported subset](docs/guide/contracts.md#expressions-and-go-bodies)
before applying a proof to your build.
