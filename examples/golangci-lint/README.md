# GoProof for golangci-lint

## Run with Z3 included

Use the [bundled linter](../../docs/guide/golangci-lint.md#run-the-bundled-linter)
for your host. It contains golangci-lint, GoProof and Z3. All you need
in the project is the [run configuration](.golangci.yml). Keep the Go
toolchain on `PATH`.

To try the [local build](../../CONTRIBUTING.md#build-bundles-with-z3)
on macOS or Linux, run this from the GoProof repository root.

```sh
lint="dist/custom-gcl-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
"$lint" run -c examples/golangci-lint/.golangci.yml ./examples/allocate
```

Expect exit 0 and no issues. To check a different project, run the same
binary from that module with `run ./...` and its own `.golangci.yml`.
You can skip the plugin build below.

## Use GoProof in your module

Save [`.custom-gcl.yml`](.custom-gcl.yml) and [`.golangci.yml`](.golangci.yml)
in your module root. The first builds golangci-lint v2.16.0 with the
published GoProof plugin. The second enables only GoProof. Merge the
settings if you already have a linter configuration.

With Git, Go and [Z3](../../docs/guide/quickstart.md#smaller-cli-with-external-z3)
on `PATH`, run the following in your module. This build uses external Z3.

```sh
go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 custom
./custom-gcl run ./...
```

You only need to build the linter once per version. The
[plugin guide](../../docs/guide/golangci-lint.md#use-the-published-module)
shows how to pin GoProof for CI. A clean lint run can include zero
contracts. Use a separate [CLI proof check](../../docs/guide/golangci-lint.md#require-proofs-in-ci)
to require at least one proven goal and no open goals.

To run GoProof separately, use the [CLI bundle with Z3](../../docs/guide/quickstart.md#single-file-cli-with-z3)
or install the CLI with your existing Z3.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

## Test local plugin changes

The rest of this page is for contributors testing local plugin changes.
Use a POSIX shell in a disposable GoProof working copy. Start each block
at the repository root. The [local configuration](local/.custom-gcl.yml)
uses `path: ../../..` to build the plugin from your files. Rebuild after
changing them.

```sh
# check build-plugin exit=0 expect=lint-version
(
    export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' CGO_ENABLED=0
    unset GOOS GOARCH
    cd examples/golangci-lint/local
    go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
        custom --destination ..
    ../custom-gcl version
)
```

Look for `v2.16.0-custom-gcl-` followed by a build identifier. Use this
binary for every run. A stock binary can report `plugin "goproof" not found`.

With golangci-lint v2.16.0 already installed, you can also build from
`examples/golangci-lint/local` using `golangci-lint custom --destination ..`.
From the repository root, confirm which GoProof copy the binary uses.

```sh
go version -m examples/golangci-lint/custom-gcl | grep -E 'goproof|=>|plugin-module-register|golang.org/x/tools[[:space:]]'
```

Expect a local GoProof replacement, plugin-module-register v0.1.2 and
x/tools v0.54.0.

## Check another module

Create a module with its own `go.mod` and copy the run configuration into
it. The module needs no GoProof dependency.

```sh
# check prepare-module exit=0 expect=ok
mkdir quota
cp examples/allocate/allocate.go \
   examples/golangci-lint/.golangci.yml quota/
(cd quota && GOWORK=off go mod init example.org/quota)
```

The example enables only `goproof` with `linters.default: none` and
`linters.enable: [goproof]`. It sets `linters.settings.custom.goproof.type`
to `module`. Run `check.sh` from the package directory. It checks `.` with
the stock Go toolchain, `GOWORK=off`, no extra tags and the example
configuration. Keep the files, configuration and environment fixed during
each run. See [what the script checks](../../docs/guide/golangci-lint.md#source-selection-and-caches) if
it stops before linting.

```sh
# check lint-clean exit=0 expect=lint-clean
(cd quota && sh ../examples/golangci-lint/check.sh lint)
```

Expect exit 0 and no issues. Now make the rejection branch grant the
request. Pin the inputs in the copy so the witness is reproducible.

```sh
# check break-quota exit=0 expect=ok
sed -e 's/used >= 0/used == 8/' -e 's/limit >= used/limit == 10/' \
    -e 's/amount >= 0/amount == 5/' \
    -e 's/return used$/return used + amount/' \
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

A `//line` directive can change the location printed by the driver. Look
inside the message for the physical file, line and column, including the
unsupported operation for `Unknown`. A violation gives both the contract
and return locations.

## Compare lint and proof results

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
`Allocate` and `NoTargets` overall (exit 2). A [CLI exit of 0](../../docs/guide/cli.md#exit-codes)
requires at least one goal and every goal proven. If a package has other
proven goals, deleting just one contract can still leave exit 0.
[Compare JSON reports](../../docs/guide/cli.md#compare-proof-scope) to detect that change.

## Run the end-to-end tests

After building the custom binary, run the
[end-to-end tests](../../cmd/goproof/custom_gcl_test.go) from the repository root.

```sh
CGO_ENABLED=0 go test -count=1 -tags=gcl_e2e -run '^TestCustomGCL$' -v ./cmd/goproof
```

The test gives each lint run a fresh `GOLANGCI_LINT_CACHE` and uses the
example's filters. It runs the GoProof CLI separately and compares the
violated goals with the JSON issues, including both goals at one return.
The log shows both exit codes for each case. With only `govet` enabled,
the self-assignment still produces exit 1, but neither GoProof issue
should appear. Missing build tools, `custom-gcl` or Z3 fail the test.
