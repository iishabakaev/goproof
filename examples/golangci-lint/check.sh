#!/bin/sh
# Run from the package directory with the example .golangci.yml.
set -eu
export GOWORK=off
flags=$(go env GOFLAGS)
if [ -n "$flags" ] || [ -n "${GOPACKAGESDRIVER:-}" ] || command -v gopackagesdriver >/dev/null; then
    echo "unsupported Go flags (including overlays) or package driver" >&2
    exit 3
fi

cache=$(mktemp -d)
trap 'rm -rf "$cache"' EXIT
export GOCACHE="$cache/go" GOLANGCI_LINT_CACHE="$cache/lint"
files=$(go list -f '{{range .CgoFiles}}{{$.ImportPath}}/{{.}}{{"\n"}}{{end}}' .)
if [ -n "$files" ]; then
    echo "unsupported cgo source $files" >&2
    exit 3
fi

case "$*" in
    lint) "$(dirname "$0")/custom-gcl" run -c .golangci.yml . ;;
    prove) "$(dirname "$0")/../../goproof" . ;;
    *) echo "usage: sh check.sh lint|prove" >&2; exit 3 ;;
esac
