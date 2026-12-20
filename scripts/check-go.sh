#!/usr/bin/env bash
# Для терминала с ограничением времени запускайте команды отдельно:
# scripts/check-go.sh base, затем scripts/check-go.sh 1 ... scripts/check-go.sh 8.
# Без аргументов выполняет все проверки, части internal/core/run — по 4 сразу.
set -euo pipefail
cd "$(dirname "$0")/.."
# /usr/bin/git на macOS — заглушка Xcode: каждый запуск git через неё вдвое дороже,
# а тесты запускают git тысячи раз.
if [[ $(command -v git) == /usr/bin/git ]] && real_git=$(xcrun -f git 2>/dev/null); then
    export PATH="$(dirname "$real_git"):$PATH"
fi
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
if [[ $part == all ]]; then
    logs=$(mktemp -d)
    trap 'rm -rf "$logs"' EXIT
    # Ядра делим между четырьмя частями, иначе тесты со сроками ждут друг друга.
    cores=$(getconf _NPROCESSORS_ONLN)
    export GOMAXPROCS=$((cores / 4 > 2 ? cores / 4 : 2))
    # Вывод части печатается целиком, когда она закончилась; упавшая не останавливает остальные.
    seq 8 | xargs -P 4 -n 1 sh -c \
        'scripts/check-go.sh "$1" >"$0/$1.log" 2>&1; rc=$?; cat "$0/$1.log"; exit $rc' "$logs"
    exit 0
fi
# Распределяем верхнеуровневые тесты по кругу, сохраняя все подтесты.
tests=$(go test -list '^(Test|Example|Fuzz)' "$pkg" | grep -E '^(Test|Example|Fuzz)')
names=$(awk -v i="$part" '(NR-1)%8 == i-1' <<< "$tests" | paste -sd '|' -)
[[ -n $names ]] || exit 1
echo "internal/core/run $part/8"
go test -count=1 -run "^($names)$" "$pkg"
