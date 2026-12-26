# Changelog

## v1.0.0

GoProof checks `//proof:` contracts on Go functions. It verifies each
return path and replays counterexamples with the target's integer width.

### Choose a download

All builds need Go 1.26 or later to load packages. Choose the OS and
architecture of the machine running the tool. On macOS and Linux,
run `chmod +x` on the downloaded binary.

| Asset | Contents |
| --- | --- |
| `goproof-<os>-<arch>` | Standalone CLI with Z3 |
| `goproof-go-<os>-<arch>.zip` | Go module with Z3 for embedding in an application |
| `custom-gcl-<os>-<arch>` | golangci-lint v2.16.0 with GoProof and Z3 |
| `custom-gcl-source.zip` | Modified linter source, dependencies, licenses and rebuild instructions in `BUILD.md`. Use the matching Go module ZIP alongside it. |
| `SHA256SUMS` and `NOTICES.txt` | Checksums and license notices |

With an existing Z3 installation, install the smaller CLI from any directory.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@v1.0.0
goproof ./...
```

### What's included

- Build a [single-file CLI](docs/guide/quickstart.md#single-file-cli-with-z3)
  with Z3 5.4.1 included for macOS, Linux and Windows on amd64 and arm64.
  Check the embedded solver with `goproof -version` and read its license
  with `goproof -z3-license`.
- Embed Z3 in [Go applications](docs/guide/library.md#build-z3-into-your-application)
  using a platform-specific module archive. Run the
  [bundled linter](docs/guide/golangci-lint.md#run-the-bundled-linter)
  without a separate solver installation.
- Check packages from Go with [`goproof.Check`](docs/guide/library.md)
  and require a complete proof with `report.Document.Proven()`.
- Use `goproof.NewAnalyzer` in a `go/analysis` driver or build the
  [golangci-lint plugin](docs/guide/golangci-lint.md).
- Inspect confirmed counterexamples and per-goal diagnostics in the
  [JSON v1 report](docs/guide/cli.md#json-reports). The Go API and CLI
  produce the same schema.
- [Compare proof scope](docs/guide/cli.md#compare-proof-scope) with
  `goproof -compare` and inspect the tool version with `goproof -version`.

Builds from the regular Go module also need
`z3` on `PATH`. See the
[supported subset](docs/guide/contracts.md#expressions-and-go-bodies)
before applying a proof to your build.
