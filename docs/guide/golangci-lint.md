# golangci-lint plugin

Build a custom linter to see contract violations alongside other lint
issues. A package without contracts can pass lint. Use the
[CLI in CI](#require-proofs-in-ci) to require at least one goal and a
proof for every goal. The plugin runs without a separate `goproof`
executable. Choose the bundled linter or build the module plugin with
an existing Z3 installation.

## Run the bundled linter

Use `custom-gcl-<os>-<arch>` (`.exe` on Windows) for the machine running
the linter. It contains golangci-lint v2.16.0, GoProof and Z3 5.4.1.
Download it from [GoProof v1.1.0](https://github.com/iishabakaev/goproof/releases/tag/v1.1.0).
The linter has the same [host requirements](quickstart.md#single-file-cli-with-z3)
as the CLI.

Put the binary and [`.golangci.yml`](../../examples/golangci-lint/.golangci.yml)
in your project root. If you have lint settings already, merge the
`goproof` entries shown below. In a POSIX shell, run

```sh
lint="./custom-gcl-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
chmod +x "$lint"
"$lint" run ./...
```

On Windows x86-64, run `.\custom-gcl-windows-amd64.exe run ./...`.
With the binary ready, you can skip `.custom-gcl.yml`, the build step
and installing Z3. Your project's `go.mod` stays unchanged.

The [custom linter sources](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/custom-gcl-source.zip)
include the modified golangci-lint code, vendored dependencies, licenses
and rebuild instructions in `BUILD.md`. Use the matching Go module ZIP
from the same release to supply GoProof and Z3.

To include the solver in a custom build with other plugins, unpack the
[bundled Go module](library.md#build-z3-into-your-application). In the
plugin entry below replace `version: latest` with `path: ../goproof-go-darwin-arm64`
or the path to your unpacked module. Keep the top-level linter version.

## Use the published module

You can run GoProof in your project without a GoProof checkout or a
change to your `go.mod`. The [module plugin builder](https://golangci-lint.run/docs/plugins/module-plugins/)
uses Git to fetch golangci-lint itself and Go modules to fetch the plugin.
Have Git, Go and [Z3](quickstart.md#1-set-up-go-and-z3) on `PATH`. The
example was tested with Go 1.27.5 and Z3 5.4.1.

Save this as [`.custom-gcl.yml`](../../examples/golangci-lint/.custom-gcl.yml)
in your project root.

```yaml
version: v2.16.0
plugins:
  - module: github.com/iishabakaev/goproof
    version: latest
    import: github.com/iishabakaev/goproof/plugin
```

For reproducible builds, replace `latest` with `v1.1.0` or the
exact version printed by
`go list -m -f '{{.Version}}' github.com/iishabakaev/goproof@latest`.

This [`.golangci.yml`](../../examples/golangci-lint/.golangci.yml)
enables only GoProof. If you already have a configuration, add `goproof`
to your enabled linters and merge its `custom` entry under `linters.settings`.

```yaml
version: "2"
run:
  tests: false
linters:
  default: none
  enable: [goproof]
  settings:
    custom:
      goproof:
        type: module
        settings:
          budget: 30s
  exclusions:
    generated: disable
issues:
  uniq-by-line: false
  max-issues-per-linter: 0
  max-same-issues: 0
```

## Build the custom linter

Build once, then run the new binary from your project root.

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 custom
./custom-gcl run ./...
```

If you have golangci-lint v2.16.0 installed, the first command can be
`golangci-lint custom`. Rebuild when you change the plugin version.
The stock linter does not include GoProof. For automated checks, review
[source selection and caches](#source-selection-and-caches) and
[how to require proofs](#require-proofs-in-ci).

## Check another module

The binary already contains GoProof. Copy just the run settings from
`.golangci.yml` to the other module and run `/path/to/custom-gcl run ./...`
from that module's root. The project needs no GoProof dependency.

Expect exit 0 for a clean run. If a promise fails, a `Violated` issue
identifies the contract, a concrete input and the return or failing
operation. A `//line` directive can affect the location printed by the
driver. Look in
the message for the physical file, line and column. The
[plugin walkthrough](../../examples/golangci-lint/README.md#check-another-module)
shows two failed promises at the same return.

## Require proofs in CI

A package without contracts can pass lint. To require a proof, install
the standalone CLI and run it as a separate step on the revision under
review. Use the same target, tags and packages for both checks. If
the job uses a bundle named `goproof`, skip the installation line.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

For repeatable CI runs, pin the same published GoProof version in the
installation command and the plugin configuration. A
[CLI exit of 0](cli.md#exit-codes) requires at least one goal and every
goal proven. Removing every contract gives `NoTargets` and exit 2.
Removing just one contract can still leave exit 0. Use
[report comparison](cli.md#compare-proof-scope) with a version that
supports `-compare` to catch that change.

## Source selection and caches

The [contributor walkthrough](../../examples/golangci-lint/README.md#test-local-plugin-changes)
uses [`check.sh`](../../examples/golangci-lint/check.sh) to check one
package in a controlled environment. The script checks the effective
`go env GOFLAGS` before running either tool.
It rejects **all** nonempty flags, including overlays, and any configured
or installed `gopackagesdriver`. Do not clear flags to bypass this check.
With an overlay the linter can read the old file from disk for both the
syntax tree and the source bytes and report no issues. Apply the replacement
to a separate checkout and check that copy instead.

The script stops if `go list .` fails or selects any `CgoFiles` in the
package. The analyzer cannot map transformed cgo files in the build cache
back to the original source reliably. Setting `CGO_ENABLED=0` checks a
different file selection. Ordinary generated Go files remain in scope.
Direct invocations skip these safeguards. For other package patterns or
build settings, repeat the preflight with the same selection as the driver.

GoProof excludes `_test.go` files. When the driver supplies a test
variant of a package, the analyzer type-checks the ordinary files
separately. A declaration confined to a test cannot change a constant
in a checked function. Failure to recover the non-test package produces
an error. A clean lint run alone cannot confirm coverage.

The plugin runs inside the linter and reuses one Z3 process for all
queries in a function. Within one linter process, all packages share
a limit of eight concurrent checks or `GOMAXPROCS`, whichever is lower.

The script creates fresh Go and linter caches each time. A warm linter
cache can bypass the analyzer entirely.

Within one process, an analyzer can reuse up to 1,024 fully proven results.
Reuse requires matching parameter and result declarations, body, contract
directives and target `int` width. It excludes helpers' callers, functions
with reference inputs or results, local allocations and dependencies on
package constants or types. Each pass still validates the current
sources and type information. Violations always need a fresh check.
Starting a new linter process discards this in-memory cache. The linter's
own package cache is separate.

## Troubleshoot a run

Try these checks on a package with a contract. The expected counts and
positions below refer to the original [Allocate example](../../examples/allocate/allocate.go).

- **Budget.** Edit `linters.settings.custom.goproof.settings.budget` in
  `.golangci.yml`. This Go duration defaults to `30s` per function.
  Try `1m` for a longer check. With `0s`, expect four `Unknown(timeout)`
  issues and exit 1. If configuration fails (exit 3), remove unknown
  keys and replace negative or malformed values such as `-1s` or `xyz`
  with `30s`. Only `budget` is supported under plugin settings.
- **Bundled Z3.** If the solver cannot start, check the host architecture
  and whether the temporary directory allows execution. A bundle never
  falls back to another solver on `PATH`.
- **Missing or changed external Z3.** A missing executable gives an `Error` at
  `12:1` when checking preconditions (lint exit 1). Check `command -v z3`
  and `z3 -version` in the linter environment. Restore the quickstart
  environment or put the intended solver first on `PATH` and rerun with
  an empty cache. A reused cache can replay stale issues even when the
  replacement has the same path and version.
- **Missing diagnostics.** Check build tags and the linter name. Another
  linter can cause exit 1 on its own. The example skips tests
  (`run.tests: false`) and includes generated code
  (`linters.exclusions.generated: disable`). Under `issues`, keep
  `uniq-by-line: false`, `max-issues-per-linter: 0` and `max-same-issues: 0`
  to avoid suppressing findings. A limit of one per linter hides the
  violation at `11:1` in the broken example.
- **Test-only packages.** With `run.tests: false`, a directory containing
  only `_test.go` files can give `incomplete typed package in analysis pass`
  (lint exit 3). Run `./custom-gcl run --tests=true ./...` to load the
  test variants. GoProof still checks only the ordinary files.
