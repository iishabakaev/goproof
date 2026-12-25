#!/usr/bin/env bash
set -euo pipefail

export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS=""
unset GOOS GOARCH CGO_ENABLED
go version
[[ $(go env GOVERSION) == go1.27.5 ]]
z3 -version | grep -E '^Z3 version 5\.4\.1( |$)'

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Сборка для хоста. Целевые настройки действуют только при вызове CLI.
CGO_ENABLED=0 go build -o "$tmp/goproof" ./cmd/goproof
check_allocate() {
    GOOS=linux GOARCH="$1" CGO_ENABLED=0 "$tmp/goproof" -timeout=30s ./examples/allocate |
        tee "$tmp/report"
    grep -Fq "GOOS=linux GOARCH=$1 int=$2 cgo=false" "$tmp/report"
    grep -Fq 'parameters=["-in" "-smt2"] budget/function=30s' "$tmp/report"
    # Код 0 возможен и после потери одного из обещаний.
    sed -n 's/^.*: Proven allocate\.Allocate ensures //p' "$tmp/report" > "$tmp/goals"
    diff -u - "$tmp/goals" <<'GOALS'
result <= limit
result >= used
amount > limit-used || result == used+amount
amount <= limit-used || result == used
GOALS
}
check_allocate 386 32
check_allocate amd64 64

gofmt -l . | tee "$tmp/unformatted"
test ! -s "$tmp/unformatted"
CGO_ENABLED=0 go build ./...

# go test возвращает 0 и при Skip, и при отсутствии теста.
test_all() {
    echo "go test ./... (CGO_ENABLED=$(go env CGO_ENABLED))"
    go test -count=1 -json ./... | tee "$tmp/tests" | jq -rj '.Output // empty'
    jq -res --arg prefix "$(go list -m)/" '
        def name: (.Package | ltrimstr($prefix)) + "/" + .Test;
        [
            "examples/allocate/TestAllocate",
            "internal/concrete/TestGoWidths",
            "internal/concrete/TestFourBit",
            "internal/formula/TestFourBit",
            "cmd/goproof/TestCLIAllocate",
            "cmd/goproof/TestCLISemanticsZ3",
            "cmd/goproof/TestCLISelection",
            "cmd/goproof/TestFailureCLI",
            "cmd/goproof/TestFailureSolverOutcomes"
        ] as $required |
        [.[] | select(.Test and .Action == "skip") | name] as $skipped |
        ($required - [.[] | select(.Test and .Action == "pass") | name]) as $missing |
        if $skipped == [] and $missing == [] then "CLI checks passed"
        else error("Skipped: \($skipped) Missing: \($missing)") end
    ' "$tmp/tests"
}
test_all
CGO_ENABLED=0 test_all
go vet ./...
git diff --check
