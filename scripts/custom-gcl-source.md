# Rebuild the GoProof edition of golangci-lint

This archive contains a modified copy of golangci-lint v2.16.0.
The custom linter is distributed under GNU GPL version 3 (see LICENSE).
We imported the GoProof module plugin in `cmd/golangci-lint/plugins.go`,
updated the module files and included the Go dependencies and their
notices in `vendor/`. The unmodified Go toolchain has its own license
in GO-LICENSE.txt. See the matching GoProof module for the GoProof and
Z3 licenses.

Use Go 1.27.5. Download `goproof-go-<os>-<arch>.zip` for the target
from the same release as this archive. It contains the GoProof sources
and the native Z3 executable used for that platform. Start with both
archives in an empty directory.

```sh
host="$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
unzip custom-gcl-source.zip
unzip "goproof-go-$host.zip"
mkdir -p custom-gcl-source/vendor/github.com/iishabakaev
mv "goproof-go-$host" custom-gcl-source/vendor/github.com/iishabakaev/goproof
cd custom-gcl-source
CGO_ENABLED=0 GOWORK=off GOPROXY=off go build -mod=vendor -trimpath -o custom-gcl ./cmd/golangci-lint
./custom-gcl run --tests=true -c vendor/github.com/iishabakaev/goproof/examples/golangci-lint/.golangci.yml ./...
```

Expect `0 issues.` The linter's `test` and `test/bench` packages contain
only test files. Use `--tests=true` so the driver loads those packages
with source files. GoProof still excludes test code from verification.

The build above leaves the default version metadata in place. The
release build sets the version and strips debug symbols. See
`scripts/build_bundle.py` in the matching GoProof tag for the exact
build flags and the wheel hashes. The upstream solver source is at
[Z3 5.4.1](https://github.com/Z3Prover/z3/releases/tag/z3-5.4.1).
