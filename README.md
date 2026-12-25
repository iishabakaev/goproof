# GoProof

GoProof checks Go functions against contracts in `//proof:` comments. For each
`ensures` line it checks every return path on the selected target and reports
a proof, a confirmed counterexample, or why the check could not finish.

[Documentation site](https://iishabakaev.github.io/goproof/) ·
[User guide](docs/guide/README.md) · [Quickstart](docs/guide/quickstart.md) ·
[Contracts](docs/guide/contracts.md) · [CLI](docs/guide/cli.md) ·
[golangci-lint plugin](docs/guide/golangci-lint.md)

## Build and check Allocate

Follow [step 1 of the quickstart](docs/guide/quickstart.md#1-set-up-go-and-z3)
to install Go 1.27.5 and Z3 5.4.1. From the repository root in the same
POSIX shell, build the CLI and check [Allocate](examples/allocate/allocate.go).

```sh
# check allocate exit=0 expect=proven4
go mod download
CGO_ENABLED=0 go build -o goproof ./cmd/goproof
./goproof ./examples/allocate
```

Expect three preconditions, four `Proven` goals and exit code 0. Continue
with the [quickstart](docs/guide/quickstart.md#2-prove-the-original-contract)
to break the rejection branch in a copy and replay the failure in a Go test.

## Development

With Git, Bash and jq also on `PATH`, run `bash scripts/ci.sh` for the CLI
or `bash scripts/ci-plugin.sh` for the analyzer, custom linter and cache tests.
The plugin job fetches golangci-lint v2.16.0 and rebuilds the
[example binary](examples/golangci-lint/README.md).

To repeat the independent `guide` job, follow the same quickstart setup above,
then run `python3 scripts/check_guide.py` from the root of a trusted checkout.
It runs the marked commands from this README and the guide in temporary copies
and prints the expected and actual results for each step. Keep Git on `PATH`
and allow network access for the Z3 install and custom linter build.

[Build and test the documentation site](site/README.md)
