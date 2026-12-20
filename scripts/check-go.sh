#!/usr/bin/env bash
# Для терминала с ограничением времени запускайте команды отдельно:
# scripts/check-go.sh base, затем scripts/check-go.sh 1 ... scripts/check-go.sh 8.
# Без аргументов выполняет все проверки. Самые долгие пакеты идут частями, по 4 сразу.
set -euo pipefail
cd "$(dirname "$0")/.."
# /usr/bin/git на macOS — заглушка Xcode: каждый запуск git через неё вдвое дороже,
# а тесты запускают git тысячи раз.
if [[ $(command -v git) == /usr/bin/git ]] && real_git=$(xcrun -f git 2>/dev/null); then
    export PATH="$(dirname "$real_git"):$PATH"
fi
core=./internal/core

# run_part <пакет> <i> <n> — i-я из n частей тестов пакета: верхнеуровневые тесты
# распределяются по кругу, все подтесты сохраняются.
run_part() {
    local tests names
    tests=$(go test -list '^(Test|Example|Fuzz)' "$core/$1" | grep -E '^(Test|Example|Fuzz)')
    names=$(awk -v i="$2" -v n="$3" '(NR-1)%n == i-1' <<< "$tests" | paste -sd '|' -)
    [[ -n $names ]] || return 1
    echo "internal/core/$1 $2/$3"
    go test -count=1 -run "^($names)$" "$core/$1"
}

# run_parts читает строки «пакет i n» и выполняет их по 4 сразу. Делить пакет на
# процессы нужно и при t.Parallel: внутри процесса Go запускает git строго по одному.
# Вывод части печатается целиком, когда она закончилась; упавшая не останавливает остальные.
run_parts() {
    local logs cores rc=0
    logs=$(mktemp -d)
    # Ядра делим между четырьмя частями, иначе тесты со сроками ждут друг друга.
    cores=$(getconf _NPROCESSORS_ONLN)
    GOMAXPROCS=$((cores / 4 > 2 ? cores / 4 : 2)) xargs -P 4 -n 3 sh -c \
        'log="$0/$1-$2.log"; scripts/check-go.sh part "$1" "$2" "$3" >"$log" 2>&1; rc=$?; cat "$log"; exit $rc' "$logs" || rc=$?
    rm -rf "$logs"
    return $rc
}

parts() { for ((i = 1; i <= $2; i++)); do echo "$1 $i $2"; done; }

part=${1-all}
case "$part" in
    base|all)
        go build ./...
        go vet ./...
        go test -count=1 $(go list ./... | grep -vE '/internal/core/(chat|gitx|run)$')
        { parts chat 4; parts gitx 4; if [[ $part == all ]]; then parts run 8; fi; } | run_parts
        ;;
    [1-8]) run_part run "$part" 8 ;;
    part) run_part "$2" "$3" "$4" ;; # внутренний вызов из run_parts
    *) echo "usage: $0 [base|1-8|all]" >&2; exit 2 ;;
esac
