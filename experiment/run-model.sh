#!/usr/bin/env bash
# Полный прогон активной модели локального стенда:
#   1) определяет model_id через /v1/models (или берёт переданный);
#   2) снимает кривую пропускной способности (1..4 слотов);
#   3) прогоняет 12 базовых задач (tasks12.jsonl, n=3, jobs=3);
#   4) прогоняет сложную задачу (tasks-hard1.jsonl, n=3, jobs=3, timeout=40).
#
#   run-model.sh [--slug <имя>] [--jobs <J, 3>] [--slots <S, 4>] [--no-hard]
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
res=$here/results
url=${INKLING_URL:-http://127.0.0.1:8004}
slug=; jobs=3; slots=4; with_hard=1
while [ $# -gt 0 ]; do
	case $1 in
		--slug) slug=$2; shift 2 ;;
		--jobs) jobs=$2; shift 2 ;;
		--slots) slots=$2; shift 2 ;;
		--no-hard) with_hard=0; shift ;;
		*) echo "run-model: неизвестная опция $1" >&2; exit 2 ;;
	esac
done

model=${INKLING_MODEL:-$(curl -fsS --max-time 5 "$url/v1/models" | jq -r '.data[0].id // empty')}
[ -n "$model" ] || { echo "run-model: стенд $url не вернул активную модель" >&2; exit 1; }
[ -n "$slug" ] || slug=$(basename "$model" | tr '[:upper:]/ ' '[:lower:]--' | tr -cd 'a-z0-9._-')

echo "== Модель стенда: $model (slug: $slug, jobs=$jobs, slots=$slots)" >&2
export INKLING_URL="$url" INKLING_MODEL="$model"

echo "$(date '+%H:%M:%S') $slug throughput start (slots=1..$slots)" >>"$res/notes.txt"
"$here/bench-throughput.sh" "$model" 600 "$slots" | tee "$res/throughput-$slug.tsv"

echo "$(date '+%H:%M:%S') $slug n3 start (n=3 jobs=$jobs tasks12)" >>"$res/notes.txt"
"$here/run-all.sh" "$res/tasks12.jsonl" "$res/$slug-n3" --agent local --n 3 --jobs "$jobs" 2>&1 | tee -a "$res/$slug-n3.log"

if [ "$with_hard" -eq 1 ]; then
	echo "$(date '+%H:%M:%S') $slug hard start (n=3 jobs=$jobs timeout=40)" >>"$res/notes.txt"
	"$here/run-all.sh" "$res/tasks-hard1.jsonl" "$res/$slug-hard" --agent local --n 3 --jobs "$jobs" --timeout 40 2>&1 | tee -a "$res/$slug-hard.log"
fi
echo "$(date '+%H:%M:%S') $slug done" >>"$res/notes.txt"
