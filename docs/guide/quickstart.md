# Quickstart

Install the CLI in any directory. You can check an existing module
immediately or follow the example below to prove a contract, break it
and reproduce the failure in Go. No GoProof checkout is required.

## 1. Set up Go and Z3

Use [Go](https://go.dev/doc/install) 1.26 or later. Choose one CLI build.
The lines starting with `# check` are shell comments used by CI.

### Single-file CLI with Z3

The bundle contains the verifier and Z3 5.4.1. You can copy just the
executable to another machine with the same OS and architecture. No
Python, installer or separate Z3 package is needed.

Download the file for the machine running GoProof, even when checking
code for a different target. [GoProof v1.1.0](https://github.com/iishabakaev/goproof/releases/tag/v1.1.0)
includes [SHA256SUMS](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/SHA256SUMS)
and [license notices](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/NOTICES.txt).

| Host | File |
| --- | --- |
| macOS 13+ on Apple Silicon | [`goproof-darwin-arm64`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-darwin-arm64) |
| macOS 13+ on Intel | [`goproof-darwin-amd64`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-darwin-amd64) |
| Linux x86-64 | [`goproof-linux-amd64`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-linux-amd64) |
| Linux ARM64 | [`goproof-linux-arm64`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-linux-arm64) |
| Windows x86-64 | [`goproof-windows-amd64.exe`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-windows-amd64.exe) |
| Windows ARM64 | [`goproof-windows-arm64.exe`](https://github.com/iishabakaev/goproof/releases/download/v1.1.0/goproof-windows-arm64.exe) |

For the same six hosts, the Go module archive and custom golangci-lint
binary each include their own solver. See the [bundle overview](../../CONTRIBUTING.md#build-bundles-with-z3)
for file names and examples.

On macOS or Linux, place the matching file in your project directory.
Run the following in a POSIX shell. The first command selects the host
file name automatically.

```sh
bin="./goproof-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
chmod +x "$bin"
"$bin" -version
"$bin" ./...
```

In PowerShell on x86-64 Windows, run
`.\goproof-windows-amd64.exe ./...`. On ARM64 use the ARM64 file.
For the remaining examples, put the file in a directory on `PATH` and
name it `goproof` (`goproof.exe` on Windows). Check that `goproof -version`
includes `bundled Z3 5.4.1`. Then [try the example](#2-prove-the-original-contract).

The bundle runs its own solver from a private temporary directory and
removes it on normal exit. The directory must allow execution. On Unix
you can select one with `TMPDIR`. Linux needs glibc and libstdc++
(the Z3 wheels target glibc 2.27 on x86-64 and 2.38 on ARM64).
Windows needs the Microsoft Visual C++ runtime. The bundle never
downloads a solver. Go may still fetch missing project dependencies.

### Smaller CLI with external Z3

If Z3 is already on `PATH`, install the CLI in any directory.

<!-- # check install exit=0 expect=ok -->
```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
```

If your shell cannot find `goproof`, add the directory from `go env GOBIN`
to `PATH`. If it is empty, the default is `bin` under the first directory
in `go env GOPATH`.

This build starts `z3` from `PATH`. Check `z3 -version`. If the
command is missing, install [Z3](https://github.com/Z3Prover/z3/releases)
and put its executable on `PATH`. On macOS with Homebrew, run
[`brew install z3`](https://formulae.brew.sh/formula/z3).

From the root of your module, check all packages with the installed CLI.

```sh
goproof ./...
```

For a single run you can skip the installation and use
`go run github.com/iishabakaev/goproof/cmd/goproof@latest ./...`.
Both options require Z3. If you see `NoTargets`, add a
[contract](contracts.md) or try the [example below](#2-prove-the-original-contract)
with the installed CLI.

### Optional local Z3 installation

To use the same solver as CI without a system installation, run the
following in a fresh directory with a POSIX shell and Python 3.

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

Keep this shell open so `z3` stays on `PATH`. CI uses Go 1.27.5
and Z3 5.4.1.

## 2. Prove the original contract

For the walkthrough, use a POSIX shell in an empty directory outside
any existing Go module or workspace. If you just created `.venv` above,
you can stay in that directory. Run each block separately from here.

Fetch [`Allocate`](../../examples/allocate/allocate.go) and its test
from the Go module cache. The download step needs network access if
the module is missing. Keep a writable original for the edits below.

```sh
# check prepare exit=0 expect=ok
go mod init example.org/quota
go mod download github.com/iishabakaev/goproof@latest
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
mkdir demo
cat "$src/examples/allocate/allocate.go" > allocate.go.orig
cp allocate.go.orig demo/allocate.go
cp "$src/examples/allocate/allocate_test.go" demo/
```

```sh
# check original exit=0 expect=proven4
goproof -timeout=1m ./demo
```

Expect **exit 0** and this final line. To see the exit code after any
command, run `echo $?` immediately afterwards.

```text
summary: Proven functions=1 open=0 incomplete=false
```

Check the target in the header and the seven directives in the report.
Lines 5–7 restrict the inputs to `used >= 0`, `limit >= used` and
`amount >= 0`. Each of the next four lines should be `Proven` for every
input satisfying all three preconditions.

```go
//proof:ensures result <= limit
//proof:ensures result >= used
//proof:ensures amount > limit-used || result == used+amount
//proof:ensures amount <= limit-used || result == used
```

Lines 8 and 9 keep the result between current usage and the limit.
Lines 10 and 11 specify what happens to the request. When the left
side of `||` is false, the right side must hold.

- `Allocate(8, 10, 2)` fits exactly. Line 10 requires **10**. Always
  returning 8 for these inputs would pass both range checks.
- `Allocate(8, 10, 5)` exceeds the remaining 2. Line 11 requires **8**.
  Granting just 2 and returning 10 would also pass both range checks.

## 3. Break the rejection branch

Change only the return on line 14 so even a rejected request adds to usage.
Run each block separately. The next few checks deliberately fail.

```sh
# check mutate exit=0 expect=ok
sed '14s/return used$/return used + amount/' \
    allocate.go.orig > demo/allocate.go
```

```sh
# check broken exit=1 expect=violation
goproof -timeout=1m ./demo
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
    -e '14s/return used$/return used + amount/' \
    allocate.go.orig > demo/allocate.go
```

```sh
# check pinned exit=1 expect=violation-pinned
goproof -timeout=1m ./demo
```

Expect **exit 1**. The first counterexample looks like this with paths
shortened.

```text
allocate.go:14:3: Violated allocate.Allocate
  allocate.go:8:1: result <= limit
  used=8 limit=10 amount=5
  amount > limit-used: true
  result=13
```

The branch is true because `5 > 10-8`. Line 14 returns 13, above the
limit of 10 (line 8) and different from the required 8 (line 11).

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
cp allocate.go.orig demo/allocate.go
cmp allocate.go.orig demo/allocate.go
go test -count=1 ./demo
```

Expect `ok` and **exit 0**. Now repeat the original verification.

```sh
# check fixed exit=0 expect=proven4
goproof -timeout=1m ./demo
```

Check that the target, three original preconditions and four promises match
step 2. All four goals should be `Proven` again, with `open=0 incomplete=false`
and **exit 0**. Leaving the equalities in place would prove the fix for
only one input.

Next, [write a contract in your own package](contracts.md),
[try eleven exercises](examples.md) or [verify an AudioPlan](audioplan.md)
on two targets.
