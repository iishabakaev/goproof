# Check and fix Allocate

What happens when a request exceeds the remaining quota? You'll prove that
[`Allocate`](../../examples/allocate/allocate.go) leaves usage unchanged,
break that rule with one edit, and reproduce the failure in Go.

## 1. Set up Go and Z3

Download Go 1.27.5 for your system from [Go downloads](https://go.dev/dl/),
follow the [installation instructions](https://go.dev/doc/install), and open
a new POSIX shell. Have `go` and `python3` on `PATH`, with Python's `venv` and
pip available. These steps were tested on macOS arm64 with Python 3.13.9.

Run each block from the root of a fresh GoProof checkout (the directory with
`go.mod`). The first block installs the Z3 solver in a local environment.

```sh
# check tools exit=0 expect=ok
go version
python3 --version
python3 -m venv .venv
.venv/bin/python -m pip install z3-solver==5.4.1.0
export PATH="$PWD/.venv/bin:$PATH"
command -v z3
z3 -version
```

Look for `go1.27.5`, a path ending in `/.venv/bin/z3`, and Z3 version
`5.4.1`. GoProof starts Z3 as a separate process. Each invocation below
sets its own search path so it works in a fresh shell too.

## 2. Prove the original contract

Build the CLI without CGO and copy both the implementation and its tests.
All edits will go into `demo/`.

```sh
# check prepare exit=0 expect=ok
go mod download
CGO_ENABLED=0 go build -o goproof ./cmd/goproof
mkdir demo
cp examples/allocate/*.go demo/
```

```sh
# check original exit=0 expect=proven4
PATH="$PWD/.venv/bin:$PATH" ./goproof -timeout=1m ./demo
```

Expect exit code **0**. To see the code after any block, run `echo $?`
immediately afterwards. Check the target in the report header. For this
build, GoProof checks every return for all inputs satisfying the three
`requires` lines together. Lines 5–7 require `used >= 0`, `limit >= used`
and `amount >= 0`.

Each `ensures` line should have its own `Proven` result.

| Line | Promise | Meaning |
| --- | --- | --- |
| 8 | `result <= limit` | Stay within the quota. |
| 9 | `result >= used` | Never reduce usage. |
| 10 | `amount > limit-used \|\| result == used+amount` | Grant the whole request if it fits. |
| 11 | `amount <= limit-used \|\| result == used` | Otherwise leave usage unchanged. |

With 8 units used out of 10, there are 2 left. In each of the last two
promises, when the left side of `||` is false, the right side must hold.

- `Allocate(8, 10, 2)` fits exactly. Line 10 requires **10**. Always
  returning 8 for these inputs would pass both range checks.
- `Allocate(8, 10, 5)` exceeds the remaining 2. Line 11 requires **8**.
  Granting just 2 and returning 10 would also pass both range checks.

## 3. Break the rejection branch

Change only the return on line 14 so even a rejected request adds to usage.

```sh
# check mutate exit=0 expect=ok
sed '14s/return used$/return used + amount/' examples/allocate/allocate.go > demo/allocate.go
```

```sh
# check broken exit=1 expect=violation
PATH="$PWD/.venv/bin:$PATH" ./goproof -timeout=1m ./demo
```

Expect **exit 1**. Find `Violated` for `result <= limit` at
`allocate.go:8:1`. Under that goal, follow the evidence to the return at
`allocate.go:14:3` (line 14, byte column 3, both counted from 1).
Read the input values, the decision at `amount > limit-used` and the result.
Z3 can find different inputs for each goal. Even line 9 can fail because
the unchecked sum can overflow the target's Go `int` and become negative.
Contract sums are exact.

## 4. Replay one failure

To see the same numbers even if Z3 chose another input, temporarily replace
the three preconditions with equalities. Keep the faulty return. This check
covers only `(8, 10, 5)`.

```sh
# check restrict exit=0 expect=ok
sed -e '5s/>= 0/== 8/' -e '6s/>= used/== 10/' -e '7s/>= 0/== 5/' \
    -e '14s/return used$/return used + amount/' examples/allocate/allocate.go > demo/allocate.go
```

```sh
# check pinned exit=1 expect=violation-pinned
PATH="$PWD/.venv/bin:$PATH" ./goproof -timeout=1m ./demo
```

Expect **exit 1**. With `used=8 limit=10 amount=5`, the branch is true
because `5 > 10-8`. Line 14 returns `result=13`, above the limit of 10
(line 8) and different from the required 8 (line 11).

GoProof checks the source without running the function. Run the
[Go test](../../examples/allocate/allocate_test.go) to call it directly.
The contract comments leave the test inputs unchanged.

```sh
# check regression exit=1 expect=test-failure
go test -count=1 ./demo
```

Expect **exit 1** and `Allocate(8, 10, 5) = 13, want 8`. The test also
exercises overflow at `MaxInt`.

## 5. Restore the full contract and fix the return

Copy back the entire file. This restores `return used` on rejection and
removes the temporary equalities. Compare the files and rerun the test.

```sh
# check restore exit=0 expect=ok
cp examples/allocate/allocate.go demo/
cmp examples/allocate/allocate.go demo/allocate.go
go test -count=1 ./demo
```

Expect `ok` and **exit 0**. Now repeat the original verification.

```sh
# check fixed exit=0 expect=proven4
PATH="$PWD/.venv/bin:$PATH" ./goproof -timeout=1m ./demo
```

Check that the target, three original preconditions and four promises match
step 2. All four goals should be `Proven` again, with `open=0 incomplete=false`
and **exit 0**. Leaving the equalities in place would prove the fix for
only one input.
