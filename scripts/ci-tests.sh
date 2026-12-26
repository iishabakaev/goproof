#!/usr/bin/env bash

# Общие ожидания для CLI, vettool и плагина без cgo.
required_sources() {
    local suite
    for suite in "$@"; do
        printf '%s\n' "cmd/goproof/$suite"/{disk,disk/warm,disk/cold,body,contract,bad,neq,gen,genbad,crlf,crbad,test,inner,invalid,unknown,violated,spoof}
    done
}

# go test возвращает 0 и при Skip, и при отсутствии теста.
check_tests() {
    jq -res --arg prefix "$(go list -m)" --rawfile required "$1" '
        def name: ((.Package | ltrimstr($prefix)) + "/" + .Test) | ltrimstr("/");
        [.[] | select(.Test and .Action == "skip") | name] as $skipped |
        (($required | split("\n") | map(select(length > 0))) -
            [.[] | select(.Test and .Action == "pass") | name]) as $missing |
        if $skipped == [] and $missing == [] then true
        else error("Skipped: \($skipped) Missing: \($missing)") end
    ' "$2" >/dev/null
}
