# Add GoProof to golangci-lint

Build a custom linter from your GoProof checkout, then run it in a separate
Go module. The plugin runs inside the linter and starts Z3 for solver queries.
Only the [CI proof check](#require-proofs-in-ci) needs the GoProof CLI.

Start with Git and follow [step 1 of the quickstart](quickstart.md#1-set-up-go-and-z3)
for Go 1.27.5 and Z3 5.4.1. Keep both on `PATH`. Run each block separately
from the root of a fresh GoProof checkout in a POSIX shell. The build needs
network access to fetch golangci-lint and its dependencies.

## Build the custom linter

The [build file](../../examples/golangci-lint/.custom-gcl.yml) pins v2.16.0.
Its `plugins` entry sets `path: ../..` relative to the example directory,
pointing at the local GoProof module. If you move the file, adjust that
path to the checkout root and keep the import
`github.com/iishabakaev/goproof/plugin`. Rebuild after changing plugin code.

```sh
# check build-plugin exit=0 expect=lint-version
(
    export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' CGO_ENABLED=0
    unset GOOS GOARCH
    cd examples/golangci-lint
    go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 custom
    ./custom-gcl version
)
```

Look for `v2.16.0-custom-gcl-` followed by a build identifier. Use this
binary for every run. A stock binary can report `plugin "goproof" not found`.

## Check another module

Create a module with its own `go.mod` and copy the
[run configuration](../../examples/golangci-lint/.golangci.yml) into it.
The module needs no GoProof dependency.

```sh
# check prepare-module exit=0 expect=ok
mkdir quota
cp examples/allocate/allocate.go examples/golangci-lint/.golangci.yml quota/
(cd quota && GOWORK=off go mod init example.org/quota)
```

The example enables only `goproof` with `linters.default: none` and
`linters.enable: [goproof]`. It sets `linters.settings.custom.goproof.type`
to `module`. Run [check.sh](../../examples/golangci-lint/check.sh) from the
package directory. It checks `.` with the stock Go toolchain, `GOWORK=off`,
no extra tags and the example configuration. Keep the files, configuration
and environment fixed throughout each run. The script creates fresh Go and
linter caches each time. A warm cache can bypass the analyzer entirely.

The script checks the effective `go env GOFLAGS` before running either tool.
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

A `//line` directive can change the location printed by the driver. Look
inside the message for the physical file, line and column, including the
unsupported operation for `Unknown`. A violation gives both the contract
and return locations.

```sh
# check lint-clean exit=0 expect=lint-clean
(cd quota && sh ../examples/golangci-lint/check.sh lint)
```

Expect exit 0 and no issues. Now make the rejection branch grant the
request. Pin the inputs in the copy so the witness is reproducible.

```sh
# check break-quota exit=0 expect=ok
sed -e 's/used >= 0/used == 8/' -e 's/limit >= used/limit == 10/' \
    -e 's/amount >= 0/amount == 5/' -e 's/return used$/return used + amount/' \
    examples/allocate/allocate.go > quota/allocate.go
```

```sh
# check lint-broken exit=1 expect=lint-violations
(cd quota && sh ../examples/golangci-lint/check.sh lint)
```

Expect exit 1 and **two** `Violated` issues from `goproof`. At
`allocate.go:8:1`, the result exceeds the limit. At `11:1`, the promise
to leave usage unchanged fails. Both point to the return at `14:3`.
With `used=8 limit=10 amount=5`, the branch `amount > limit-used` is true.
The return gives 13 instead of 8.

## Require proofs in CI

For this demo only, restore the full input domain and the correct return.

```sh
# check restore-quota exit=0 expect=ok
cp examples/allocate/allocate.go quota/
```

In CI, run the CLI on the revision under review as a separate required
step with the same target, tags and package selection as the linter.

```sh
# check prove-quota exit=0 expect=proven4
CGO_ENABLED=0 go build -o goproof ./cmd/goproof
(cd quota && sh ../examples/golangci-lint/check.sh prove)
```

Expect four `Proven` goals and exit 0. To see why lint alone is insufficient,
remove the contracts from the copy.

```sh
# check remove-contracts exit=0 expect=ok
sed '/^\/\/proof:/d' examples/allocate/allocate.go > quota/allocate.go
```

```sh
# check lint-plain exit=0 expect=lint-clean
(cd quota && sh ../examples/golangci-lint/check.sh lint)
```

```sh
# check prove-plain exit=2 expect=no-targets
(cd quota && sh ../examples/golangci-lint/check.sh prove)
```

The linter still exits 0 without issues. The CLI reports `Skipped` for
`Allocate` and `NoTargets` overall (exit 2). A [CLI exit of 0](cli.md#exit-codes)
requires at least one goal and every goal proven. Review the goal list
and preconditions too. Other proven goals can mask a deleted contract.

## Troubleshoot a run

Start from the original module in [Check another module](#check-another-module).
Restore `quota/allocate.go` from the example before testing settings.

- **Budget.** Edit `linters.settings.custom.goproof.settings.budget` in
  `quota/.golangci.yml`. This Go duration defaults to `30s` per function.
  Try `1m` for a longer check. With `0s`, expect four `Unknown(timeout)`
  issues and exit 1. If configuration fails (exit 3), remove unknown
  keys and replace negative or malformed values such as `-1s` or `xyz`
  with `30s`. Only `budget` is supported under plugin settings.
- **Missing or changed Z3.** A missing executable gives an `Error` at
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
