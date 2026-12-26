# Check Allocate

The [implementation](allocate.go) has three preconditions and four
postconditions. The CLI should prove all four and exit 0.

## With the single-file CLI

Use the [bundle for your host](../../docs/guide/quickstart.md#single-file-cli-with-z3).
With the binary named `goproof` on `PATH`, run `goproof .` in this
directory. Go must be installed. No external Z3 is needed.

To try a [local build](../../CONTRIBUTING.md#build-bundles-with-z3)
from the repository root on macOS or Linux, run these commands.

```sh
bin="dist/goproof-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
"$bin" -version
"$bin" ./examples/allocate
go test ./examples/allocate
```

In PowerShell on x86-64 Windows, run
`.\dist\goproof-windows-amd64.exe ./examples/allocate`.

## With Z3 on PATH

You can run the same example from any directory in a POSIX shell.
Go fetches the CLI and example in one step.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
src=$(go list -m -f '{{.Dir}}' github.com/iishabakaev/goproof@latest)
(cd "$src" && goproof ./examples/allocate)
```

The [quickstart](../../docs/guide/quickstart.md#3-break-the-rejection-branch)
shows how to introduce a bug in a copy and replay it in a Go test.
