# Running GoProof and reading the report

```text
goproof [flags] [package-pattern ...]
goproof -compare BASE.json HEAD.json
```

Run the blocks below in order from the root of a fresh repository copy
in a POSIX shell. Start with Go and Z3 on `PATH` as in the
[build instructions](../../README.md#build-and-check-allocate).
Use the built binary to observe its exit codes directly. Some checks below
deliberately fail. Run each block separately.

```sh
# check build-cli exit=0 expect=ok
CGO_ENABLED=0 go build -o goproof ./cmd/goproof
```

```sh
# check help exit=0 expect=help
./goproof -h
```

## Select packages and a target

Put flags before package patterns. With no patterns, GoProof checks `.`
(the current package). Use `./...` for a recursive selection or list
patterns such as `./examples/allocate ./cmd/goproof` in the current module
or workspace. Imports supply type information. Only selected packages
contribute goals.

* `GOOS`, `GOARCH` and `CGO_ENABLED` select the target build. Filename
  suffixes and build constraints apply. Selected generated files count.
  Files excluded by the build and `_test.go` files are outside the check.
* GoProof reads the Go environment, including `GOFLAGS`. By default it
  supplies no extra tags. A nonempty `-tags=demo,debug` supplies a
  comma-separated list that overrides tags from `GOFLAGS`.
* The CLI rejects an active `-overlay` in `GOFLAGS`, including settings
  from `GOENV`. Go may build different contents under the same file name
  that GoProof reads from disk. To check that build, apply the overlay's
  replacements, additions and deletions to a separate copy of the source
  tree. Run GoProof in that copy without the overlay, keeping the other
  build settings unchanged.
* `-timeout` sets one budget per function, shared across its goals.
  The default is `30s`. Use a duration such as `5s` or `2m`. Zero expires
  immediately. Negative durations and invalid flags give exit 3.
* GoProof looks up `go` and the solver executable `z3` on `PATH`. It runs
  Z3 with `-in -smt2`. Building GoProof with CGO disabled above applies
  only to the verifier itself.

Run the host binary once per target. These commands set the analysis
environment separately for each run.

```sh
# check linux386 exit=0 expect=proven4-32
GOOS=linux GOARCH=386 CGO_ENABLED=0 ./goproof -tags=demo -timeout=1m ./examples/allocate
```

```sh
# check linuxamd64 exit=0 expect=proven4-64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 ./goproof -tags=demo -timeout=1m ./examples/allocate
```

Check the header for GoProof, Go and solver versions, target, `int=32`
then `int=64`, `cgo=false`, `GOFLAGS`, `tags=["demo"]`, patterns and
`budget/function=1m0s`. Both runs should list `allocate.go`, the three
`requires` at lines 5–7 and four `Proven` goals at lines 8–11.

```text
summary: Proven functions=1 open=0 incomplete=false
```

## Find the cause of a result

Start at the final `summary`. The `functions` count includes skipped
functions. For each function, look for its status and `open` count.
Find `(open)` on individual `ensures` lines to locate unresolved goals.
A confirmed violation can coexist with open goals. Check the diagnostics
and any `stopped` line even if another function succeeded.

| Status | What to do |
| --- | --- |
| `Proven` | Compare the files, assumptions and promises with the intended [contract](contracts.md) and the previous revision. |
| `Violated` | Follow the return and condition positions. Reproduce the input in a Go test, check the intended result and correct the discrepancy. |
| `Unknown` | Inspect the reason. Simplify unsupported Go, retry a timeout with more time or keep the goal open if the solver cannot decide. |
| `Invalid` | Correct the directive, expression or inconsistent preconditions and rerun the whole function. |
| `Skipped` | Confirm that leaving this function without a contract was intentional. |
| `NoTargets` | Loading succeeded without any goals. Check patterns, build tags, selected files and directive spelling. |
| `Error` | Fix loading or typing errors, check solver availability and protocol diagnostics, or report a tool failure with the build header and reproducer. |

For a violation, the goal line names the promise. The witness starts at
the failing `return` and points back to the condition. Positions are
physical `file:line:byte-column`, both numbers starting at one. Read
the inputs in signature order, branch decisions and actual result.
GoProof rechecks the witness against the source without executing the
package. Different inputs can expose the same defect. See the
[32-bit overflow example](contracts.md#overflow-on-two-targets).

### Unsupported signatures and calls

When the directives parse but the signature is unsupported, GoProof
skips type checking the contract. It also points to the first call
through a selector that Go identifies as a method or package function,
even in unreachable code. To see both diagnostics, create a `demo`
directory at the repository root and save this as `demo/price.go`.

```go
package demo

type Amount int

func (x Amount) Less(y Amount) bool { return x < y }

//proof:ensures ok == (x < y)
func Cheaper(x, y Amount) (ok bool) {
	return x.Less(y)
}
```

Run `./goproof ./demo`. The first `Unknown` diagnostic for `Cheaper` points
to `Amount` at `price.go:8:19`. The second points to `Less` at
`price.go:9:11`. With `./goproof -json ./demo`, both appear in the
function's `diagnostics` array. The single goal stays open and both
commands exit 2.

### Open goals and incomplete reports

```sh
# check timeout exit=2 expect=timeout4
./goproof -timeout=0 ./examples/allocate
```

Expect four `Unknown(timeout)` goals marked `(open)` and a deadline
diagnostic. The solver version can be unavailable if no query ran.

```text
summary: Unknown functions=1 open=4 incomplete=true
```

`incomplete=true` flags errors or interrupted checks. Independent results
remain useful. An unsupported body can leave goals open even with
`incomplete=false`. Conversely, a solver launch error can give `open=0`
because only `Unknown` goals count as open. Require a `Proven` summary
for a successful analysis.

## Exit codes

Read the table from top to bottom. The first matching row wins.

| Exit | Condition |
| --- | --- |
| 3 | Any `Error` or `Invalid`, even alongside a violation. |
| 1 | Any `Violated`, even alongside `Unknown(timeout)`. |
| 2 | Any `Unknown` or a `NoTargets` run. |
| 0 | At least one goal and every goal `Proven`. `Skipped` contributes no goals. |

Help exits 0 without analyzing any packages. To reproduce the mixed
case deterministically, run the [regression test](../../cmd/goproof/failures_test.go)
with controlled solver responses and time. It checks a confirmed
violation in `p.Defect`, an open timeout in `p.Checked` and **report exit
code 1**. The test process itself exits 0 when those assertions pass.

```sh
# check mixed exit=0 expect=mixed-pass
go test -count=1 -v -run '^TestFailureSolverOutcomes$/^violation_then_timeout$' ./cmd/goproof
```

The CLI package has only unannotated functions. Expect `Skipped` entries
and `summary: NoTargets` (exit 2).

```sh
# check no-targets exit=2 expect=no-targets
./goproof ./cmd/goproof
```

Finally, restrict `PATH` for one command to the Go installation's binary
directory, assuming it contains no Z3. Allocate needs a precondition
query, so expect `Error` with `preconditions: z3:`, a missing executable
diagnostic and `incomplete=true` (exit 3).

```sh
# check missing-z3 exit=3 expect=missing-z3
CGO_ENABLED=0 PATH="$(go env GOROOT)/bin" ./goproof ./examples/allocate
```

## Path limit

GoProof counts up to 128 syntactic paths per function, including
unreachable paths. Different branch decisions can lead to the same
`return` and still count separately. All goals share this count.
On attempt 129, GoProof discards the partial traversal before checking
coverage or looking for violations. Every goal in that function stays
open. Even a real defect can go undetected.

Look for `path limit 128, attempted 129` in the text report or in
`diagnostics[].message` on the function and each goal in JSON.
For this function alone, expect `status` of `Unknown`, `incomplete` set
to true and all its goals included in `counts.open`. Analysis exits 2.
Comparison rejects an incomplete report on either side with exit 3.

Increasing `-timeout` can help with `Unknown(timeout)` when the function
runs out of time. It cannot raise the path limit. Simplify the branching
and check the contract again. The path count does not bound recursion
depth, formula length or the number of goals. It gives no memory guarantee.

## Compare proof scope

`-json` writes one UTF-8 JSON document (schema 1) to stdout, including
on analysis failure. The [analysis exit codes](#exit-codes) still apply.
Help and argument errors are outside the format. A write failure exits 3.
Check `status`, `incomplete` and `counts` for annotated and skipped functions,
goals by status and open goals. Inspect each package's files and functions
for signatures, requirements, goals, diagnostics and witnesses. Integer
witness values are decimal strings to preserve all bits. Protect reports
because diagnostics and `GOFLAGS` can expose local paths.

### Create a baseline

Start in the disposable repository copy above at a reviewed commit.
This example copies just Allocate into a small module. In CI, use a
trusted job with a clean checkout of the accepted SHA. Pin the host
binary, Go and Z3. Keep the same relative package patterns and build
settings on both sides. Stop on any failed setup or proof command.

```sh
# check baseline exit=0 expect=base-json
mkdir accepted baseline
echo 'module example.org/quota' > accepted/go.mod
cp examples/allocate/allocate.go accepted/
for arch in 386 amd64; do
  (cd accepted && GOOS=linux GOARCH="$arch" CGO_ENABLED=0 ../goproof -json .) > "baseline/$arch.json" || exit 1
done
```

Review all three requirements and four proven goals in each report.
Store each baseline as a protected artifact tied to the accepted SHA,
tool versions and target. Mount these artifacts read-only in the PR job.
If one is missing, stop and regenerate it from the accepted revision.

### Check the candidate

Simulate a PR that deletes the exact allocation rule on line 10.
In CI, use the actual candidate checkout and a trusted command in an
isolated job. Give it a separate output directory and no credentials
to replace baselines. Never accept a report supplied by the PR.

```sh
# check candidate exit=0 expect=head-json
mkdir candidate reports
cp accepted/go.mod candidate/
sed '10d' accepted/allocate.go > candidate/allocate.go
for arch in 386 amd64; do
  (cd candidate && GOOS=linux GOARCH="$arch" CGO_ENABLED=0 ../goproof -json .) > "reports/$arch.json" || exit 1
done
```

Both proofs exit 0. Only three promises remain. Run each comparison
separately and expect exit 1 twice.

```sh
# check compare386 exit=1 expect=lost-goal
./goproof -compare baseline/386.json reports/386.json
```

```sh
# check compareamd64 exit=1 expect=lost-goal
./goproof -compare baseline/amd64.json reports/amd64.json
```

```text
example.org/quota.Allocate ensures - allocate.go:10:1 amount > limit-used || result == used+amount (1 -> 0)
```

The minus sign marks a removal. The count fell from one occurrence to
zero. A function that always returns `used` now meets the remaining
promises. Restore the rule unless the change is intentional. After
explicit review and acceptance, rerun the trusted baseline job on the
new accepted SHA and keep the previous artifacts for audit.

### Interpret comparison results

`goproof -compare BASE.json HEAD.json` takes no other flags. It only
reads reports and needs neither source files nor Z3. Apply the first
matching row. Require 0 for each target in CI.

| Exit | Meaning |
| --- | --- |
| 3 | Invalid invocation, I/O error or unusable input. Check stderr for the side and reason. Both reports must be valid schema 1, complete and Proven with at least one goal. |
| 2 | Configuration differs. Inspect GoProof, build and solver fields on stdout. Tags and patterns compare as sets. Recheck both revisions with the same tools, settings and budget. |
| 1 | Scope changed. Review additions and removals on stdout, including repeated conditions. |
| 0 | `scope unchanged` on stdout. |

Scope includes packages, selected filenames and annotated functions
by package path and name, with their file, signature and separate
`requires` and `ensures` lists. Comparison ignores directive order,
spacing between tokens, line shifts and checkout roots. It counts
duplicates and keeps parentheses and operand order. Even equivalent
rewrites can differ. Adding a skipped function to an existing file or
changing only a body can leave scope unchanged.

Comparison is syntactic. It cannot judge logical strength, establish
equivalence of implementations or authenticate JSON. A forged report
can omit goals and adjust counts consistently. See
[Review the scope of a proof](contracts.md#review-the-scope-of-a-proof).
