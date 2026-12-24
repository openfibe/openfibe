#!/usr/bin/env bash
# Для терминала с ограничением времени запускайте команды отдельно:
# scripts/check-go.sh base, затем scripts/check-go.sh 1 ... scripts/check-go.sh 8.
# Без аргументов выбирает fast с кешем результатов. Для свежего прогона используйте all. Самые долгие пакеты идут частями, по 4 сразу по умолчанию.
set -euo pipefail
cd "$(dirname "$0")/.."
# /usr/bin/git на macOS — заглушка Xcode: каждый запуск git через неё вдвое дороже,
# а тесты запускают git тысячи раз.
if [[ $(command -v git) == /usr/bin/git ]] && real_git=$(xcrun -f git 2>/dev/null); then
    export PATH="$(dirname "$real_git"):$PATH"
fi
core=./internal/core

# fast разрешает кеш Go только для локальной разработки.
# bench печатает 20 самых долгих верхнеуровневых тестов.
worker_logs=
mode=${1-fast}
jobs=${CHECK_GO_JOBS:-4}
if ! [[ $jobs =~ ^[1-9][0-9]?$ ]]; then
    echo "invalid CHECK_GO_JOBS (expected 1-99)" >&2
    exit 2
fi

list_tests() {
    go test -list '^(Test|Example|Fuzz)' "$core/$1" | grep -E '^(Test|Example|Fuzz)'
}

# Сохраняем распределение по кругу и все подтесты.
run_part() {
    local names
    names=$(awk -v i="$2" -v n="$3" '(NR-1)%n == i-1' "$logs/$1.list" | paste -sd '|' -) || return 1
    [[ -n $names ]] || return 1
    echo "internal/core/$1 $2/$3"
    go test "${flags[@]}" -run "^($names)$" "$core/$1"
}

# Вывод каждой части целиком. При ошибке показываем также подробный журнал.
check_batch() {
    local file="$logs/$1.log" rc=0
    shift
    "$@" >"$file" 2>&1 || rc=$?
    if [[ $mode == bench && $rc == 0 ]]; then
        awk '/^(ok[[:space:]]|\?|internal\/core\/)/' "$file"
    else
        cat "$file"
    fi
    return "$rc"
}

# Внутренний вызов использует список и каталог родительской проверки.
if [[ $mode == worker ]]; then
    worker_logs=$2
    mode=$3
    shift 3
fi
flags=(-count=1)
case "$mode" in
    fast) flags=(-timeout=10m) ;;
    bench) flags+=(-v) ;;
    all|base|[1-8]|part) ;;
    *) echo "usage: $0 [fast|all|bench|base|1-8] (default: fast)" >&2; exit 2 ;;
esac

if [[ -n ${worker_logs:-} ]]; then
    logs=$worker_logs
    check_batch "$1-$2" run_part "$@"
    exit
fi
logs=$(mktemp -d)
trap 'rm -rf "$logs"' EXIT
case "$mode" in
    [1-8]) list_tests run >"$logs/run.list"; run_part run "$mode" 8; exit ;;
    part) list_tests "$2" >"$logs/$2.list"; run_part "$2" "$3" "$4"; exit ;;
esac

parts() { for ((i = 1; i <= $2; i++)); do echo "$1 $i $2"; done; }

go build ./...
go vet ./...
packages=$(go list ./... | grep -vE '/internal/core/(chat|gitx|run)$')
check_batch base go test "${flags[@]}" $packages

# Сначала самые долгие пакеты. Один список на пакет для всех исполнителей.
if [[ $mode != base ]]; then
    list_tests run >"$logs/run.list"
    # По замерам bench TestAuthorCorrection занимает до нескольких минут.
    # Его номер части меняется при добавлении тестов.
    first=$(awk '$1 == "TestAuthorCorrection" {print (NR-1)%8+1}' "$logs/run.list")
    parts run 8 | awk -v first="$first" '$2 == first {print; next} {rest = rest $0 ORS} END {printf "%s", rest}' >"$logs/queue"
fi
for pkg in chat gitx; do
    list_tests "$pkg" >"$logs/$pkg.list"
    parts "$pkg" 4 >>"$logs/queue"
done

cores=$(getconf _NPROCESSORS_ONLN)
export GOMAXPROCS=$((cores / jobs > 2 ? cores / jobs : 2))
xargs -P "$jobs" -n 3 scripts/check-go.sh worker "$logs" "$mode" <"$logs/queue"

if [[ $mode == bench ]]; then
    awk '/^--- PASS: / && $3 !~ /\// {gsub(/[()s]/,"",$4); print $4, $3}' "$logs"/*.log |
        LC_ALL=C sort -nr | sed -n '1,20p'
fi
echo "check-go $mode: ${SECONDS}s"
