# Run GoProof inside golangci-lint

Start at the repository root in a POSIX shell with Go 1.27.5, Git,
golangci-lint v2.16.0 and [Z3 5.4.1](../../README.md#build-and-check-allocate)
on `PATH`. The build fetches golangci-lint and its Go dependencies.
The [build configuration](.custom-gcl.yml) resolves `../..` from this
example directory. It imports the local plugin without a GoProof release.

```sh
export GOWORK=off GOFLAGS='' GOTOOLCHAIN=local CGO_ENABLED=0
unset GOOS GOARCH
cd examples/golangci-lint
golangci-lint custom
./custom-gcl version
go version -m ./custom-gcl | grep -E 'goproof|=>|plugin-module-register|golang.org/x/tools[[:space:]]'
cd ../..
```

Expect v2.16.0-custom-gcl, a local GoProof replacement,
plugin-module-register v0.1.2 and x/tools v0.54.0. Rebuild after changing
the plugin. The analyzer runs in the linter process and starts Z3 for
solver queries. It needs no `goproof` executable.

Run from the module root. Use the [explicit configuration](.golangci.yml)
and a fresh cache for every invocation. Reusing the cache can hide a
[changed or missing solver](../../docs/guide/golangci-lint.md#troubleshoot-a-run).
The example checks non-test files including generated code, without
issue limits or deduplication by line.

```sh
check_contracts() (
    cache=$(mktemp -d) || exit 1
    trap 'rm -rf "$cache"' EXIT
    GOLANGCI_LINT_CACHE="$cache" ./examples/golangci-lint/custom-gcl run \
        -c examples/golangci-lint/.golangci.yml "$@"
)
check_contracts ./examples/allocate
```

Expect exit 0 and no issues. A clean lint run does not establish that
any contracts were checked. Use the GoProof CLI for a proof summary.

In the same shell, reproduce a faulty rejection on input `8, 10, 5`.
Only the temporary copy changes.

```sh
demo=$(mktemp -d ./allocate-demo.XXXXXX)
sed -e 's/used >= 0/used == 8/' -e 's/limit >= used/limit == 10/' \
    -e 's/amount >= 0/amount == 5/' -e 's/return used$/return used + amount/' \
    examples/allocate/allocate.go > "$demo/allocate.go"
check_contracts "$demo" || echo "exit $?"
rm -r "$demo"
```

Expect exit 1 and two `Violated` issues from `goproof` at 8:1 and 11:1.
Both point to the return at 14:3 with result 13 instead of 8.

The only plugin setting is `budget`, a Go duration string per function.
Omitting it gives 30s. Try `budget: 0s` and rerun the original package
to see four `Unknown(timeout)` issues (exit 1). A negative duration,
a malformed value or an unknown key fails configuration (exit 3).

## Run the end-to-end tests

From the repository root with the environment above, rebuild the local
plugin and run [the end-to-end tests](../../cmd/goproof/custom_gcl_test.go).

```sh
(cd examples/golangci-lint && golangci-lint custom) &&
    go test -count=1 -tags=gcl_e2e -run '^TestCustomGCL$' -v ./cmd/goproof
```

The test gives each lint run a fresh `GOLANGCI_LINT_CACHE` and uses the
example's filters. It runs the GoProof CLI separately and compares the
violated goals with the JSON issues, including both goals at one return.
The log shows both exit codes for each case. With only `govet` enabled,
the self-assignment still produces exit 1, but neither GoProof issue
should appear. Missing build tools, `custom-gcl` or Z3 fail the test.
