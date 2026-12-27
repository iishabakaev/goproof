# CLI reference

Use `goproof` to check packages for one target build. Use `goproof -compare`
to check whether two successful runs covered the same files and contracts.

```text
goproof [flags] [package-pattern ...]
goproof -compare BASE.json HEAD.json
```

## Install and run

The [single-file CLI](quickstart.md#single-file-cli-with-z3) includes
Z3 and requires Go 1.26+ on `PATH`. If you already have Go and Z3, you
can install the smaller build.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

From your own module, run `goproof ./...`. For a one-off check with
external Z3, use
`go run github.com/iishabakaev/goproof/cmd/goproof@latest ./...`.
Use the installed binary for CI and the examples below so you can read
the [exit codes](#exit-codes) directly.

This guide covers [v1.1.0](https://github.com/iishabakaev/goproof/releases/tag/v1.1.0).
Run `goproof -version` to identify your build. For an older installation,
check the [report changes](../guide/library.md#upgrading-from-v100).
To try a change before release,
see [testing a working copy](../../CONTRIBUTING.md#test-a-working-copy).

```sh
# check help exit=0 expect=help
goproof -h
```

## Flags

Put analysis flags before package patterns. With no patterns, GoProof
checks the current package (`.`).

| Flag | Effect |
| --- | --- |
| `-tags=demo,debug` | Select additional [Go build tags](#select-packages-and-a-target). By default the CLI supplies no extra tags. |
| `-timeout=1m` | Set a time limit per function, shared by all its goals. The default is `30s`. |
| `-json` | Write one [JSON report](#json-reports) to stdout. The default is a text report. |
| `-version` | Print the GoProof version and exit. The single-file build also identifies the bundled solver. A local build may show `(devel)`. |
| `-z3-license` | Print the Z3 license and exit. Available only in the single-file build. |
| `-h` | Print usage and exit 0 without analyzing any packages. |

`-compare BASE.json HEAD.json` is a separate command. It accepts no
analysis flags and has its own [exit codes](#interpret-comparison-results).

## Select packages and a target

Use `./...` for a recursive selection or list patterns such as
`./api ./internal/quota` in the current module or workspace.
Imports supply type information. Only selected packages contribute goals.

* `GOOS`, `GOARCH` and `CGO_ENABLED` select the target build. Filename
  suffixes and build constraints apply. Selected generated files count.
  Files excluded by the build and `_test.go` files are outside the check.
* A nonempty `-tags=demo,debug` overrides tags from `GOFLAGS`. Separate
  tags with commas.
* The CLI rejects an active `-overlay` in `GOFLAGS`, including settings
  from `GOENV`. Go may build different contents under the same file name
  that GoProof reads from disk. To check that build, apply the overlay's
  replacements, additions and deletions to a separate copy of the source
  tree. Run GoProof in that copy without the overlay, keeping the other
  build settings unchanged.

### Timeouts and solver processes

* `-timeout` sets one budget per function, shared across its goals.
  The budget starts when verification of that function begins, after any
  wait for a worker. The default is `30s`. Use a duration such as `5s` or
  `2m`. Zero expires immediately. Negative durations and invalid flags give exit 3.
* Both builds find `go` on `PATH`. The bundle uses its own Z3 even if
  `PATH` contains another solver. The smaller build finds `z3` on `PATH`.
  Both run Z3 with `-in -smt2` and check up to eight functions in parallel, limited
  by `GOMAXPROCS`. Self-contained functions with matching parameter and
  result declarations, bodies and contracts can share a successful proof
  within a run. Reuse excludes calls to helpers, dependencies on package
  constants or types, reference inputs or results, and local allocations.
  No proofs are saved between CLI runs.

### Check two targets

For the remaining examples, open a POSIX shell in an empty directory
outside any Go workspace. Copy the example from the Go module cache
after installing the CLI. Keep this directory for the rest of the page.

```sh
# check prepare-cli exit=0 expect=ok
go mod init example.org/guide
go mod download github.com/iishabakaev/goproof@latest
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
mkdir -p examples/allocate
cp "$src/examples/allocate/allocate.go" examples/allocate/
```

Run the installed binary once per target. Run each block separately.
Some later checks deliberately fail.

```sh
# check linux386 exit=0 expect=proven4-32
GOOS=linux GOARCH=386 CGO_ENABLED=0 \
    goproof -tags=demo -timeout=1m ./examples/allocate
```

```sh
# check linuxamd64 exit=0 expect=proven4-64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 \
    goproof -tags=demo -timeout=1m ./examples/allocate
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
Find `(open)` on individual `ensures` or `safe` lines to locate unresolved goals.
A confirmed violation can coexist with open goals. Check the diagnostics
and any `stopped` line even if another function succeeded.

| Status | What to do |
| --- | --- |
| `Proven` | Review the [scope of the proof](contracts.md#review-the-scope-of-a-proof) against the intended behavior and previous revision. |
| `Violated` | [Reproduce the input in a Go test](quickstart.md#4-replay-one-failure). Inspect the return or the failing operation. |
| `Unknown` | Look for [unsupported Go](contracts.md#expressions-and-go-bodies), a [timeout](#open-goals-and-incomplete-reports), the [path limit](#path-limit) or an inconclusive solver response. |
| `Invalid` | Correct the [directive](contracts.md#placement-and-scope), expression or inconsistent preconditions and rerun the whole function. |
| `Skipped` | Confirm that leaving this function without a contract was intentional. |
| `NoTargets` | Loading succeeded without any goals. Check patterns, build tags, selected files and directive spelling. |
| `Error` | Fix loading or typing errors, check solver availability and protocol diagnostics, or report a tool failure with the build header and reproducer. |

For a violation, the goal line names the promise. The witness shows
the inputs in signature order and the branch decisions. Look for the
`return` and its results, or the failing operation if the body panicked.
Positions are physical `file:line:byte-column`, both numbers starting at
one. GoProof rechecks the witness against the source without executing
the package. Different inputs can expose the same defect. See the
[32-bit overflow example](contracts.md#overflow-on-two-targets).

### Unsupported signatures and calls

GoProof supports a type defined on `int`, but a method call is outside
the [supported subset](contracts.md#direct-calls). In the
[example module](#check-two-targets), create a directory for this case.

<!-- # check prepare-price exit=0 expect=ok -->
```sh
mkdir demo
```

Save this as `demo/price.go`. Run `gofmt` before checking it so the byte
columns match even if your browser replaced tabs with spaces.

```go
package demo

type Amount int

func (x Amount) Less(y Amount) bool { return x < y }

//proof:ensures ok == (x < y)
func Cheaper(x, y Amount) (ok bool) {
	return x.Less(y)
}
```

<!-- # check price exit=2 expect=unsupported-call -->
```sh
gofmt -w demo/price.go
goproof -json ./demo
```

Expect exit 2. The `diagnostics` array for `Cheaper` contains one entry
at `price.go:9:9`, the start of `x.Less(y)`. Its one goal at `7:1`
is `Unknown`. The unannotated method is `Skipped`. Replace the call with
`x < y` to prove the goal.

With an unsupported signature, GoProof still parses the directives
but skips type checking them. In that case it can also flag the first
method or package function called by selector, even in unreachable code.

### Open goals and incomplete reports

```sh
# check timeout exit=2 expect=timeout4
goproof -timeout=0 ./examples/allocate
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

For text and JSON analysis, read the table from top to bottom. The first
matching row wins. For `-compare`, see [comparison results](#interpret-comparison-results).

| Exit | Condition |
| --- | --- |
| 3 | Invalid arguments, a report write failure or any `Error` or `Invalid`, even alongside a violation. |
| 1 | Any `Violated`, even alongside `Unknown(timeout)`. |
| 2 | Any `Unknown` or a `NoTargets` run. |
| 0 | At least one goal and every goal `Proven`. `Skipped` contributes no goals. |

### Mixed results

To reproduce a mixed result, run the [regression test](../../cmd/goproof/failures_test.go)
with controlled solver responses and time. It checks a confirmed
violation in `p.Defect`, an open timeout in `p.Checked` and **report exit
code 1**. The test process itself exits 0 when those assertions pass.

```sh
# check mixed exit=0 expect=mixed-pass
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
(
    cd "$src" &&
    go test -count=1 -v \
        -run '^TestFailureSolverOutcomes$/^violation_then_timeout$' \
        ./cmd/goproof
)
```

### No contracts

Make a copy of Allocate without its contract. Expect `Skipped` and
`summary: NoTargets` (exit 2).

```sh
# check no-targets exit=2 expect=no-targets
mkdir plain
sed '/^\/\/proof:/d' examples/allocate/allocate.go > plain/allocate.go
goproof ./plain
```

### Missing Z3

This example applies to the **external Z3 build**. The bundle proves
the four goals even when `z3` is absent from `PATH`. If the bundle
reports `prepare bundled Z3`, check permissions and free space in your
temporary directory.

Restrict `PATH` for one command to the Go installation's binary
directory, assuming it contains no Z3. Allocate needs a precondition
query, so expect `Error` with `preconditions: z3:`, a missing executable
diagnostic and `incomplete=true` (exit 3).

```sh
# check missing-z3 exit=3 expect=missing-z3
cli=$(command -v goproof)
CGO_ENABLED=0 PATH="$(go env GOROOT)/bin" "$cli" ./examples/allocate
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

### Other limits

These are separate from the timeout. Reaching a limit can leave goals
`Unknown` even if no counterexample appears.

- A function's type layout can expand to 4,096 nodes, depth 64 and
  1 MiB of field paths in total. A root check allows 32 nested calls
  and 1,024 call expansions, including repeated calls. A separate
  65,536-unit budget counts each expanded helper path, its steps and
  its input and result components.
- Read expansion is limited to 1,024 accesses, 8,192 observed scalar
  components and 262,144 pairwise equalities per query. Slice lengths
  are symbolic. A feasible input and a confirmed counterexample must
  fit each backing array in the target address space. For example,
  `len(s) == 2147483647` for `s []int` can leave a check `Unknown` on
  386 even though the length itself fits in `int`.
- For a [local allocation](contracts.md#local-slices-and-loops), GoProof
  must establish a conservative limit of 2,147,483,647 bytes per slice
  (536,870,911 `int` elements on 386 or 268,435,455 on amd64).
  Exceeding it leaves the check open. A confirmed negative length
  gives `Violated`. Actual memory availability is outside the proof.
- Replaying a candidate counterexample allows 1,048,576 loop iterations
  in total. This limit applies to replay. Proving a supported fill uses
  induction and can cover longer loops.

## JSON reports

Save a report with `goproof -json ./examples/allocate > allocate.json`.
GoProof writes one UTF-8 JSON document (schema 1) to stdout, including
on analysis failure. The [analysis exit codes](#exit-codes) still apply.
Help and argument errors are outside the format. A write failure exits 3.

| To find | Read |
| --- | --- |
| Overall result and unresolved goals | `status`, `incomplete`, `counts.open` and `counts.byStatus` |
| How much code was checked | `counts.annotated`, `counts.skipped`, `counts.goals` and `packages[].files` |
| Tool versions and target | `goproof`, `build` and `solver` |
| Preconditions and goals | Each entry in `packages[].functions` has `requires` and `goals` arrays. A `safe` goal has `"kind":"safe"` and empty `expr`. An `ensures` goal omits `kind`. |
| A counterexample | Read `inputs`, `branches` and any `failure` under `goals[].witnesses[]`. A normal return has `returnPos` and `result`. |

Check `diagnostics` at the report, package, function and goal levels.
Protect reports because diagnostics and `build.goFlags` can expose local
paths. See the [Allocate report](../../internal/report/testdata/proven.json),
[field definitions](../../report/report.go) and [Go reader](../guide/library.md#read-a-counterexample).

### Results and failures

One result uses `signature.result` and a single value in the witness.
Two or more use `signature.results` and an array in `witness.result`,
both in declaration order. Use the signature to distinguish several
results from one struct.

- Integers are signed decimal strings. Booleans are JSON Booleans.
  Strings are quoted Go literals. After JSON decoding, apply
  `strconv.Unquote` to recover the original bytes, including invalid UTF-8.
- A struct is an array of `name` and `value` pairs in field order,
  recursively. A nil reference is `{"nil":true}`. A non-nil pointer has
  `pointee`. A non-nil slice has decimal `length` and sparse `elements`
  in increasing index order. Each element's `name` is its decimal index.
  Fill unobserved elements with zero values for replay.
- `failure.phase` is `body` for a panic before return. Both `returnPos`
  and `result` are absent. An unsafe access in a postcondition has
  phase `ensures` and retains the actual return and result. An ordinary
  false postcondition has no `failure`.
- Read `failure.pos` for the operation. Its `kind` is `nilDereference`,
  `indexOutOfRange` or `negativeLength`. When present, `index`, `length`
  and zero-based loop `iteration` are decimal strings.

## Compare proof scope

Deleting one `ensures` line can leave both revisions with a `Proven`
summary. Use `-compare` to detect the change. Generate one pair of reports
per target using the same GoProof binary. Compare each pair only after both
analysis commands exit 0.

### Create a baseline

Start in the [example module](#check-two-targets). This exercise copies
just Allocate into a second module. In CI, use a trusted job with a
clean copy of your own project's accepted revision. Pin the host
binary, Go and Z3. Keep the same relative package patterns and build
settings on both sides. Stop on any failed setup or proof command.

```sh
# check baseline exit=0 expect=base-json
mkdir accepted baseline
echo 'module example.org/quota' > accepted/go.mod
cp examples/allocate/allocate.go accepted/
for arch in 386 amd64; do
  (
    cd accepted &&
      GOOS=linux GOARCH="$arch" CGO_ENABLED=0 goproof -json .
  ) > "baseline/$arch.json" || exit 1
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
  (
    cd candidate &&
      GOOS=linux GOARCH="$arch" CGO_ENABLED=0 goproof -json .
  ) > "reports/$arch.json" || exit 1
done
```

Both proofs exit 0. Only three promises remain. Run each comparison
separately and expect exit 1 twice.

```sh
# check compare386 exit=1 expect=lost-goal
goproof -compare baseline/386.json reports/386.json
```

```sh
# check compareamd64 exit=1 expect=lost-goal
goproof -compare baseline/amd64.json reports/amd64.json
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
by package path and name, with their file, signature (including result
order), `requires`, `ensures` and `safe`. Comparison ignores directive order,
spacing between tokens, line shifts and checkout roots. It counts
duplicates and keeps parentheses, operand order and spaces inside
string literals. Even equivalent
rewrites can differ. Adding a skipped function to an existing file or
changing only a body can leave scope unchanged.

Comparison is syntactic. It cannot judge logical strength, establish
equivalence of implementations or authenticate JSON. A forged report
can omit goals and adjust counts consistently. See
[Review the scope of a proof](contracts.md#review-the-scope-of-a-proof).

### Which reports can be compared?

Keep the original `-json` files from the same CLI for both revisions.
Offline comparison can reconstruct signatures using `int`, `bool` and
`string`, slices of those scalars and pointers to those values or slices.
A complete `Proven` report can still fail comparison with **exit 3**,
even when compared with itself.

- JSON v1 lacks definitions of named types such as `Codec` or `Request`
  and values of package constants used in directives. Such constants
  set `externalConstants`, even when declared in the same file.
  In this repository, `Group` in [seats](examples.md#11-group-booking)
  prevents comparison of that package, the whole workshop and `./...`.
- For a contract without external constants, `builtinBooleans: true`
  confirms that a free `true` or `false` refers to a predeclared constant.
  A parameter or result of that name is bound by the signature.
  A v1.0.0 report using a free Boolean constant lacks this confirmation.
  Recheck both revisions with the same v1.1.0 CLI. Adding the flag by
  hand cannot recover the binding.
- The reader rejects damaged input, including unpaired UTF-16 surrogate
  escapes, duplicate keys and unknown fields. Re-encoding JSON with an
  older client can also lose information.

Keep the full proof run. Generate separate reports for comparable
packages and review the remaining contracts, types and constants in
the source. Never discard fields to force a match or treat exit 3 as
an unchanged scope.
