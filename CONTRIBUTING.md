# Contributing to GoProof

To try the published CLI with [Go and Z3](docs/guide/quickstart.md#smaller-cli-with-external-z3),
run these commands in a Go module with contracts.

```sh
go install github.com/iishabakaev/goproof/cmd/goproof@latest
goproof ./...
```

The [quickstart](docs/guide/quickstart.md) includes a sample package.
Please follow our [community guidelines](CODE_OF_CONDUCT.md).
Contributions use the project's [MIT License](LICENSE).

## Report a bug

For sensitive reports, follow the [security policy](SECURITY.md) first.

[Open an issue](https://github.com/iishabakaev/goproof/issues) with a small
Go package that reproduces the problem. Include the contract, the command
you ran, the exit code and the result you expected. For a suspected false
proof, include an input that meets the preconditions and a Go test showing
the failing result.

The report header records the target, build flags, solver and time budget.
Remove private paths, module names and sensitive flag values before sharing
it. For plugin issues, include the linter version and relevant settings.

## Find the code

| Area | Where to start |
| --- | --- |
| Public Go API and report types | [goproof.go](goproof.go), [report](report), [example](examples/check/main.go) |
| Worked examples | [Contract exercises](docs/guide/examples.md), [AudioPlan](docs/guide/audioplan.md) |
| Shared CLI and library checks | [internal/check](internal/check) |
| CLI options, reports and exit codes | [cmd/goproof](cmd/goproof), [internal/report](internal/report) |
| Selecting packages and functions | [loader](internal/loader), [targets](internal/targets) |
| Parsing directives and checking supported Go | [directive](internal/directive), [contract](internal/contract), [subset](internal/subset) |
| Checking return paths with Z3 | [verify](internal/verify), [paths](internal/paths), [formula](internal/formula), [proof](internal/proof), [solver](internal/solver) |
| Replaying counterexamples | [witness](internal/witness), [concrete](internal/concrete) |
| golangci-lint integration | [analyzer](internal/analyzer), [plugin](plugin), [example configuration](examples/golangci-lint) |

## Test a working copy

The remaining development commands assume a POSIX shell at the repository
root with Go and Z3 on `PATH`. To test unpublished changes without
replacing your installed CLI, run the local source directly.

```sh
go run ./cmd/goproof ./examples/allocate
go run ./examples/check ./examples/allocate
go test ./examples/audioplan ./examples/workshop/...
go run ./cmd/goproof ./examples/audioplan ./examples/workshop/...
```

Expect 4 goals for Allocate, 12 for AudioPlan and 45 for the workshop.
The [guide checks](#edit-the-docs) also run the deliberately broken
versions in temporary directories. Review package constants and type
definitions in the source when [offline comparison](docs/guide/cli.md#which-reports-can-be-compared)
cannot reconstruct them.

To try the working copy in other projects, install it with
`go install ./cmd/goproof`. Repeat the versioned installation above to
switch back. For plugin development use the
[local build configuration](examples/golangci-lint/README.md#test-local-plugin-changes).

## Build bundles with Z3

Use Go 1.26+ and Python 3.11+ with pip. For the custom linter use
Go 1.27.5 and network access. From the repository root, build and test
all three artifacts for the host without installing Z3.

```sh
python3 scripts/build_bundle.py --plugin
host="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
python3 scripts/test_bundle.py "dist/goproof-$host" "dist/custom-gcl-$host"
```

| Output in `dist/` | Use |
| --- | --- |
| `goproof-<host>` | [Single-file CLI](docs/guide/quickstart.md#single-file-cli-with-z3) |
| `goproof-go-<host>.zip` | [Go module for applications](docs/guide/library.md#build-z3-into-your-application) and analysis drivers |
| `custom-gcl-<host>` | [golangci-lint with GoProof](examples/golangci-lint/README.md#run-with-z3-included), built with `--plugin` |
| `custom-gcl-source.zip` | Linter source, third-party dependencies and rebuild instructions, produced by the Linux amd64 plugin build for all hosts |

Omit `--plugin` and the second test argument to build and check just
the CLI and module. In PowerShell, use `python` and add `.exe` to both
binary names. For other [supported hosts](docs/guide/quickstart.md#single-file-cli-with-z3),
pass explicit targets such as `python3 scripts/build_bundle.py --plugin linux-amd64 linux-arm64`.
Run the tests on each matching host.

The [builder](scripts/build_bundle.py) downloads the matching
[`z3-solver` wheel](https://pypi.org/project/z3-solver/5.4.1.0/) with pip
and requires its pinned SHA-256 digest. It extracts only the native
executable and compresses it. In a temporary copy of the module, the
builder replaces `internal/solver/external.go` with a platform-specific
`go:embed` declaration. The CLI, Go archive and custom linter use the
same copy. The `--plugin` option downloads the pinned golangci-lint
module, verifies its Go checksum and adds the GoProof plugin import and
a local module replacement. This keeps the modified sources available
for the [source archive](scripts/custom-gcl-source.md).
No solver binary is stored in the repository. Neither Python nor pip
is used at runtime.

For Z3 updates, compare each wheel digest against the
[upstream release](https://github.com/Z3Prover/z3/releases/tag/z3-5.4.1),
review the [license](internal/solver/Z3-LICENSE.txt) and update the
version in the builder, tests, CI and documentation together. Run the
[bundle tests](scripts/test_bundle.py) and keep each artifact with its
`.sha256` file. Review [golangci-lint's license](https://github.com/golangci/golangci-lint/blob/v2.16.0/LICENSE)
and dependency notices before distributing a custom linter.

## Check a change

For a bug fix, reproduce the failure first. For a new rule, test both a
function that satisfies it and one that violates it. Changes to integer
semantics need cases on both 32- and 64-bit targets. The
[Allocate tests](cmd/goproof/allocate_test.go) cover exact fits, rejection
and overflow.

```sh
gofmt -l .
CGO_ENABLED=0 go build ./...
go test ./...
CGO_ENABLED=0 go test ./...
go vet ./...
git diff --check
```

Expect no output from `gofmt -l` or `git diff --check`. Check the relevant
tests for skips if you run without Z3.

Keep the public API usable from outside the module. Add examples or tests
in `package goproof_test` and preserve the JSON v1 fixture when changing
report code. The [library guide](docs/guide/library.md) exercises the API
from a separate module. Run `go mod tidy -diff` after dependency changes.

### Reproduce CI locally

The [GoProof workflow](.github/workflows/ci.yml) uses Go 1.27.5 and Z3
5.4.1. A separate job builds all packages and runs the library tests
with the race detector on Go 1.26.x. The Bash scripts also use Git and
`jq`. Run the check that matches your change.

| Command | What it checks |
| --- | --- |
| `go test -race . ./report ./internal/check ./internal/report ./internal/analyzer ./internal/verify ./internal/solver ./plugin` | Tests the public API, report handling and solver integration with race detection. Requires cgo and a C compiler. |
| `bash scripts/ci.sh` | Builds the CLI, proves all four Allocate goals on Linux 386 and amd64, and checks that required tests ran. |
| `bash scripts/ci-plugin.sh` | Rebuilds the [custom linter](examples/golangci-lint/README.md) with golangci-lint v2.16.0 and tests the analyzer, plugin and caches. Requires network access and a C compiler for cgo tests. |
| `python3 -B scripts/test_check_guide.py -v` | Runs the documented examples and tests the example checker. Requires Python 3 with `venv`, pip, Git and network access. |

## Edit the docs

The [user guide](docs/guide/README.md) is the source for both GitHub and
the [documentation site](https://iishabakaev.github.io/goproof/). Use
relative Markdown links with the `.md` extension.

To run just the examples, use `python3 scripts/check_guide.py` in a trusted
checkout. It executes shell blocks marked with `# check` in the block
or in an HTML comment directly above it. A temporary Go module proxy
serves your changes as `@latest`. Each user guide page starts with an
empty directory and its own `GOBIN`. The plugin development example
uses a disposable source copy. Blocks on the same page share files but
run in separate shells. When adding a checked example,
update the expected steps in [the checker](scripts/check_guide.py) and
its [tests](scripts/test_check_guide.py).

To check the rendered pages, set up the site environment once with
`uv` from the repository root.

```sh
uv venv --python 3.13.9 site/.venv
uv pip install --python site/.venv/bin/python -r site/requirements.txt
```

Rebuild after editing the Markdown and check the result locally.

```sh
site/.venv/bin/mkdocs build -f site/mkdocs.yml
site/.venv/bin/python site/check.py
```

See the [site instructions](site/README.md) for a browser preview and
additional tests. The [Site workflow](.github/workflows/site.yml) checks
pull requests without publishing them.

## Send a pull request

Keep the change focused. Explain the behavior before and after the change,
link any related issue and list the checks you ran. Call out changes to
preconditions, goals or selected files explicitly. Two revisions can both
pass while [checking different properties](docs/guide/cli.md#compare-proof-scope).

## Prepare a release

1. Review the public API, CLI behavior and JSON schema. Record the version
   under a heading such as `## v1.1.0` in the [changelog](CHANGELOG.md).
   The release body comes from that section. Update the download links
   and document breaking changes and migrations.
2. Verify a clean checkout with the checks above. Test the
   [separate consumer module](docs/guide/library.md) and review all files
   that will ship, including the license. Check the CI results for the
   exact commit on `main`. The [GoProof workflow](.github/workflows/ci.yml)
   keeps the tested platform builds for seven days.
3. When ready to publish, follow the
   [Go module release workflow](https://go.dev/doc/modules/publishing)
   with one stable `vMAJOR.MINOR.PATCH` tag at the module root. A tag push
   rebuilds and tests every platform, checks the complete set of assets
   and creates the GitHub release. The publication job is the only job
   with permission to write repository contents. Use a new version for
   corrections.
4. In a fresh module without a local replacement, verify
   `go get github.com/iishabakaev/goproof@$version` and
   `go install github.com/iishabakaev/goproof/cmd/goproof@$version`
   with `version` set to the published tag. Check `goproof -version`, run
   the example and inspect the package documentation on pkg.go.dev.
5. Verify the release downloads against `SHA256SUMS`. Check the CLI's
   `-version` and the [linter rebuild](scripts/custom-gcl-source.md).
   The [documentation site](site/README.md) has its own deployment workflow.
