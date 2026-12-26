#!/usr/bin/env bash
# Запуск из корня после сборки examples/golangci-lint/custom-gcl с Z3 и jq в PATH.
#   bash scripts/plugin-cache.sh                 # 10 пар запусков, код 0
#   bash scripts/plugin-cache.sh --inject-stale  # расхождение на шаге 9, код 1
set -euo pipefail

export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS='' CGO_ENABLED=0
unset GOOS GOARCH
example=$PWD/examples/golangci-lint
REAL_Z3=$(command -v z3) || { echo 'z3 required in PATH' >&2; exit 1; }
if [[ $REAL_Z3 != /* ]]; then REAL_Z3=$PWD/$REAL_Z3; fi
export REAL_Z3
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export GOCACHE="$tmp/go-build" GOMODCACHE="$tmp/go-mod"
go_bin=$(go env GOROOT)/bin
mkdir "$tmp/bin" "$tmp/target"
sed -e 's/used >= 0/used == 8/' -e 's/limit >= used/limit == 10/' \
    -e 's/amount >= 0/amount == 5/' -e 's/return used$/return used + amount/' \
    examples/allocate/allocate.go > "$tmp/target/allocate.go"
# С физическим путём линтер сокращает имена файлов в сообщениях до allocate.go.
cd -P "$tmp/target"
go mod init example.org/target

# Один путь для рабочего Z3 и двух подмен. У второй совпадают и -version,
# и ответ на SMT-LIB (get-info :version). В журнал попадают только запросы.
cat > "$tmp/real" <<'SH'
#!/bin/sh
set -eu
if [ "$1" != -version ]; then echo real >> "$TRACE"; fi
exec "$REAL_Z3" "$@"
SH
cat > "$tmp/mock" <<'SH'
#!/bin/sh
set -eu
if [ "$1" = -version ]; then echo "$CLI_VERSION"; exit; fi
echo mock >> "$TRACE"
while IFS= read -r line; do
    case "$line" in
        '(get-info :version)') echo "$SMT_VERSION" ;;
        '(check-sat)') echo unknown ;;
        '(get-info :reason-unknown)') echo '(:reason-unknown "mock limit")' ;;
        '(echo "goproof-end")') echo goproof-end ;;
    esac
done
SH
cli_version=$("$REAL_Z3" -version)
smt_version=$(echo '(get-info :version)' | "$REAL_Z3" -in -smt2)

issue() {
    printf 'goproof\tallocate.go\t%s\t1\t%s\n' "$1" "$2"
}

expected() {
    local line condition
    case "$1" in
        Violated)
            local witness='used=8 limit=10 amount=5 (amount > limit-used)=true result=13'
            issue 8 "Violated allocate.Allocate result <= limit $witness ensures allocate.go:8:1 return allocate.go:14:3"
            issue 11 "Violated allocate.Allocate amount <= limit-used || result == used $witness ensures allocate.go:11:1 return allocate.go:14:3"
            ;;
        Error)
            issue 12 "Error allocate.Allocate: preconditions: z3: exec: \"z3\": executable file not found in \$PATH"
            ;;
        Unknown|'Unknown(timeout)')
            for line in 8 9 10 11; do
                condition=$(sed -n "${line}s|^//proof:ensures ||p" allocate.go)
                issue "$line" "$1 allocate.Allocate ensures $condition: $2"
            done
            ;;
    esac
}

run_lint() {
    local name=$1 cache=$2 rc=0
    export TRACE="$tmp/$name.log"
    : > "$TRACE"
    PATH="$search" GOLANGCI_LINT_CACHE="$cache" "$example/custom-gcl" run \
        -c .golangci.yml --output.json.path "$tmp/$name.json" --output.text.path /dev/null . \
        >/dev/null || rc=$?
    echo "$name budget=$budget solver=$solver exit=$rc calls=[$(paste -sd, "$TRACE")]"
    [[ $rc == 1 ]]
    jq -r '.Issues | sort_by(.Pos.Line)[] |
        [.FromLinter, .Pos.Filename, .Pos.Line, .Pos.Column, .Text] | @tsv' \
        "$tmp/$name.json" > "$tmp/$name.out"
}

for step in {1..10}; do
    budget=30s
    solver=real
    search="$tmp/bin:$go_bin"
    export CLI_VERSION="$cli_version" SMT_VERSION="$smt_version"
    status=Violated
    reason=''
    case $step in
        3) budget=0s; status='Unknown(timeout)'; reason='context deadline exceeded' ;;
        5) solver=absent; search=$go_bin; status=Error ;;
        7|9)
            solver=mock
            if [[ $step == 7 ]]; then
                CLI_VERSION='Z3 version 0.0.1'
                SMT_VERSION='(:version "0.0.1")'
            fi
            status=Unknown
            reason='preconditions: mock limit'
            ;;
    esac
    if [[ $solver != absent ]]; then
        cp "$tmp/$solver" "$tmp/bin/z3"
        chmod +x "$tmp/bin/z3"
    fi
    sed "s/budget: 30s/budget: $budget/" "$example/.golangci.yml" > .golangci.yml

    # Бинарный файл Z3 может измениться при прежних версии и конфигурации.
    mkdir "$tmp/$step-clean"
    run_lint "$step-clean" "$tmp/$step-clean"
    cache=$(mktemp -d "$tmp/lint.XXXXXX")
    run_lint "$step-fresh" "$cache"
    if [[ ${1:-} == --inject-stale && $step == 9 ]]; then
        cp "$tmp/1-fresh.out" "$tmp/9-fresh.out"
    fi
    expected "$status" "$reason" > "$tmp/expected"
    diff -u "$tmp/expected" "$tmp/$step-clean.out"
    diff -u "$tmp/$step-clean.out" "$tmp/$step-fresh.out"
    diff -u "$tmp/$step-clean.log" "$tmp/$step-fresh.log"
    case $status in
        Violated) grep -qx real "$TRACE" ;;
        Unknown) grep -qx mock "$TRACE" ;;
        *) [[ ! -s $TRACE ]] ;;
    esac
    echo "$step $status OK"
done
