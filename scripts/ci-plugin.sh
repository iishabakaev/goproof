#!/usr/bin/env bash
set -euo pipefail

export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' CGO_ENABLED=0
unset GOOS GOARCH
go version
[[ $(go env GOVERSION) == go1.27.5 ]]
z3 -version | grep -E '^Z3 version 5\.4\.1( |$)'

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# Собираем на хосте. Тесты анализатора и плагина сами выбирают цели.
lint=examples/golangci-lint/custom-gcl
(
    cd examples/golangci-lint/local
    go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 custom --destination "$tmp"
)
"$tmp/custom-gcl" version | grep -F 'version v2.16.0-custom-gcl-'
go version -m "$tmp/custom-gcl" | grep -F $'\t=>\t'"$PWD"$'\t(devel)'
mv "$tmp/custom-gcl" "$lint"

go test -count=1 -tags=gcl_e2e -json -run '^Test(Analyzer|CustomGCL)' ./cmd/goproof |
    tee "$tmp/tests" | jq -rj '.Output // empty'

# Даже пропуск подтеста или удаление строки таблицы не должны дать зелёный CI.
printf '%s\n' \
    cmd/goproof/TestAnalyzerAllocate/{386,amd64}/{original,alwaysUsed,restoredAfterUsed,alwaysSum,restoredAfterSum,sumGuard,restoredAfterGuard,exactFit,refusal,maxInt,restored} \
    cmd/goproof/TestAnalyzerAllocate/amd64/maxInt32 \
    cmd/goproof/TestAnalyzerDiagnostics/{contradiction,typo,unsupported,noContracts,skipped} \
    cmd/goproof/TestAnalyzerSolverOutcomes/{proof,unknown_preconditions,timeout,violation_then_timeout,malformed_reply,violation_then_malformed_reply,false_witness,violation_then_false_witness} \
    cmd/goproof/TestCustomGCL/{original,alwaysSum,restored,refusal,disabled,together,included,excluded,386,amd64,invalid,unsupported,timeout,missingZ3,plain} \
    > "$tmp/required"
source scripts/ci-tests.sh
required_sources TestAnalyzerSources TestCustomGCLSources >> "$tmp/required"
check_tests "$tmp/required" "$tmp/tests"
echo 'Analyzer and plugin checks passed'

printf '%s\n' cmd/goproof/Test{Analyzer,CustomGCL}Sources/cgo > "$tmp/required-cgo"
CGO_ENABLED=1 CC="${CC:-cc}" go test -count=1 -tags=gcl_e2e -json \
    -run '^Test(Analyzer|CustomGCL)Sources$/^cgo$' ./cmd/goproof |
    tee "$tmp/tests-cgo" | jq -rj '.Output // empty'
check_tests "$tmp/required-cgo" "$tmp/tests-cgo"
echo 'CGO checks passed'

bash scripts/plugin-cache.sh | tee "$tmp/cache"
grep -E '^[0-9]+ .* OK$' "$tmp/cache" | diff -u - <(printf '%s\n' \
    '1 Violated OK' '2 Violated OK' '3 Unknown(timeout) OK' '4 Violated OK' \
    '5 Error OK' '6 Violated OK' '7 Unknown OK' '8 Violated OK' '9 Unknown OK' '10 Violated OK')
echo 'Plugin cache checks passed'
