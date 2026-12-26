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
go mod tidy -diff
go mod verify
CGO_ENABLED=0 go build ./...

source scripts/ci-tests.sh
printf '%s\n' \
    TestCheck{Allocate,Target/{386,amd64},Failures/{build,missingZ3,invalid,unsupported,timeout},Invocation} \
    report/TestProven internal/check/TestModuleVersion cmd/goproof/{TestLibraryJSON,TestVersion} \
    examples/allocate/TestAllocate \
    internal/concrete/{TestGoWidths,TestFourBit} \
    internal/formula/TestFourBit \
    internal/verify/TestZ3Continuations/{386,amd64}/{F0,F1,F2,F4,F6,F8,early,late,independent,unreachable} \
    internal/proof/TestZ3ContinuationGap/{386,amd64} \
    internal/verify/{TestContinuationStops,TestZ3ContinuationBadModel} \
    cmd/goproof/{TestCLIAllocate,TestCLISemanticsZ3,TestCLISelection,TestFailureCLI,TestFailureSolverOutcomes} \
    cmd/goproof/TestCLISelection/{valid,requiresOnly,empty,typo,detached,name,type,shadow,call,panic,loop,uint} \
    cmd/goproof/TestCLISelection/{format/{before,after},tags/{both,first}} \
    cmd/goproof/TestCLISemanticsZ3/{386,amd64}/{flip,identity,exactContract,wrappedBody,unreachable,reachable,contradictoryRequires,contradictoryEnsures} \
    cmd/goproof/TestCLIAllocate/{386,amd64}/{original,alwaysUsed,restoredAfterUsed,alwaysSum,restoredAfterSum,sumGuard,restoredAfterGuard,exactFit,refusal,maxInt,restored} \
    cmd/goproof/TestCLIAllocate/amd64/maxInt32 \
    cmd/goproof/TestCLISolverProcess/{deadline,stable,coverage,violation,mixed_timeout,mixed_protocol,no_targets} \
    cmd/goproof/TestCLIJSON/{386,amd64}/{original,skipped,refusal,free,overflow,noTargets,timeout,conflict,missingZ3,loadError} \
    cmd/goproof/TestCLIJSON/{386,amd64}/{unknownOverProven,violatedOverUnknown,invalidOverViolated,errorOverViolated} \
    cmd/goproof/TestCLICompare/{NewRoot,Comment,Whitespace,Reorder,Body,RemoveGoal,ReplaceWithDuplicate,NarrowRequires,AddGoal,Signature} \
    cmd/goproof/TestCLICompare/{RenameFile,SameName,RemoveRootContract,RemovePackage,LastContract,BadReturn,Tags,Architecture} \
    cmd/goproof/TestCLICompare/{ReorderDuplicates,RemoveDuplicate,MovePackage,ExcludeFile,TagsExcludeFile,TagsNoTargets} \
    cmd/goproof/TestCLICompare/{RemoveBesideProven,AddSkipped,TruncatedBase,MissingBase,UnknownSchema} \
    cmd/goproof/TestFailureCLI/{broken_package,missing_Z3,broken_package_with_violation_from_Z3} \
    cmd/goproof/TestFailureSolverOutcomes/{proof,unknown_preconditions,timeout,violation_then_timeout,malformed_reply,violation_then_malformed_reply,false_witness,violation_then_false_witness} \
    cmd/goproof/TestCLIOverlay/{original,body,space,contract,disk,restored}/{386,amd64} \
    > "$tmp/required"
required_sources TestAnalyzerSources >> "$tmp/required"

test_all() {
    echo "go test ./... (CGO_ENABLED=$(go env CGO_ENABLED))"
    go test -count=1 -json ./... | tee "$tmp/tests" | jq -rj '.Output // empty'
    check_tests "$tmp/required" "$tmp/tests"
    echo 'CLI checks passed'
}
test_all
CGO_ENABLED=0 test_all
go vet ./...
git diff --check
