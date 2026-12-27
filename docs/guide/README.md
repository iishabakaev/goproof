# User guide

Use the [single-file CLI with Z3](quickstart.md#single-file-cli-with-z3)
to check your module with just Go 1.26+ installed. If you already have
[Go and Z3](quickstart.md#1-set-up-go-and-z3) on `PATH`, run these
commands from your module root.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

For a single run, use `go run github.com/iishabakaev/goproof/cmd/goproof@latest ./...`.
Neither command adds a dependency to your module. If you haven't written a
contract yet, follow the [quickstart](quickstart.md) to prove four properties
of [`Allocate`](../../examples/allocate/allocate.go) and reproduce a bug in a Go test.

## Check your code

- [Write your first contract](contracts.md) in an existing Go package.
- [Try eleven worked examples](examples.md). Start with a percentage,
  [size a batch under a quota](examples.md#10-batch-sizing) or
  [verify a group booking](examples.md#11-group-booking).
- [Verify an AudioPlan](audioplan.md). Separate the plan from the encoder,
  prove the order of its steps and check the output stream.
- [Check the supported syntax](contracts.md#expressions-and-go-bodies)
  before annotating a function.
- [Choose packages, build tags and a target](cli.md#select-packages-and-a-target).
- [See how the same input behaves on 32- and 64-bit targets](contracts.md#overflow-on-two-targets).

## Understand a result

| What you see | Where to look |
| --- | --- |
| `Violated` | Reproduce the [wrong result](quickstart.md#4-replay-one-failure) or [unsafe access](audioplan.md#check-the-output-stream) in a test. |
| `Unknown` | Check for [unsupported Go](contracts.md#invalid-contract-or-unsupported-go), a [timeout](cli.md#open-goals-and-incomplete-reports) or the [path limit](cli.md#path-limit). |
| `Invalid` | Check [directive placement and names](contracts.md#placement-and-scope) and whether all preconditions can hold together. |
| `Skipped` or `NoTargets` | [Check the package selection](cli.md#select-packages-and-a-target) and confirm that the selected functions have contracts. |
| `Error` | [Read the diagnostics](cli.md#find-the-cause-of-a-result) and check the package build and solver installation. |
| `Proven` | [Review what the proof covers](contracts.md#review-the-scope-of-a-proof). |

## Automate checks

- [Use GoProof from Go](library.md) and [embed Z3 in the application](library.md#build-z3-into-your-application).
- [Upgrade report readers from v1.0.0](library.md#upgrading-from-v100) and
  [check which reports can be compared](cli.md#which-reports-can-be-compared).
- [Run GoProof inside golangci-lint](golangci-lint.md) with the [bundled linter](golangci-lint.md#run-the-bundled-linter) or an existing Z3.
- [Require a proof in CI](golangci-lint.md#require-proofs-in-ci) using the
  [analysis exit codes](cli.md#exit-codes).
- [Save JSON reports](cli.md#json-reports) and [compare revisions](cli.md#compare-proof-scope)
  to detect changes to the contract or selected files.

[Project overview](../../README.md) · [Contributing](../../CONTRIBUTING.md)
