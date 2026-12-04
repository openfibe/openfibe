#!/usr/bin/env bash
# Прогоняет best-of.sh по всем задачам подряд (кандидаты задачи — параллельно).
# Уже посчитанные задачи каталога прогона пропускает: прерванный прогон
# продолжается тем же вызовом.
#
#   run-all.sh <tasks.jsonl> <каталог прогона> [опции best-of.sh]
set -u
here=$(cd "$(dirname "$0")" && pwd)
tasks=${1:?tasks.jsonl}; run=${2:?каталог прогона}; shift 2
mkdir -p "$run"
for id in $(jq -r .id "$tasks"); do
	grep -q "\"task\":\"$id\"" "$run/tasks.jsonl" 2>/dev/null && continue
	echo "== $(date '+%H:%M') $id" >&2
	"$here/best-of.sh" "$tasks" "$id" "$run" "$@"
done
"$here/summarize.sh" "$run"
