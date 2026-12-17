#!/usr/bin/env bash
# Для терминала с ограничением времени запускайте команды отдельно:
# scripts/check-go.sh base, затем scripts/check-go.sh 1 ... scripts/check-go.sh 8.
# Без аргументов выполняет все проверки.
set -euo pipefail
cd "$(dirname "$0")/.."
pkg=./internal/core/run
part=${1-all}
case "$part" in
    base|all)
        go build ./...
        go vet ./...
        packages=$(go list ./... | grep -vxF "$(go list "$pkg")")
        go test -count=1 $packages
        if [[ $part == base ]]; then exit 0; fi
        ;;
    [1-8]) ;;
    *) echo "usage: $0 [base|1-8|all]" >&2; exit 2 ;;
esac
# Распределяем верхнеуровневые тесты по кругу, сохраняя все подтесты.
tests=$(go test -list '^(Test|Example|Fuzz)' "$pkg" | grep -E '^(Test|Example|Fuzz)')
for i in {1..8}; do
    if [[ $part != all && $part != "$i" ]]; then continue; fi
    names=$(awk -v i="$i" '(NR-1)%8 == i-1' <<< "$tests" | paste -sd '|' -)
    [[ -n $names ]] || exit 1
    echo "internal/core/run $i/8"
    go test -count=1 -run "^($names)$" "$pkg"
done
