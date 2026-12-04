#!/usr/bin/env bash
# Итоги прогона: доля решённых задач одним кандидатом (pass@1, среднее по
# кандидатам) и хотя бы одним из N (pass@N), время, дисквалификации.
#
#   summarize.sh <каталог прогона>
set -u
run=${1:?каталог прогона}
jq -rs '
	def pct: (. * 1000 | round) / 10;
	(map({task, green: (if .gate and .dq == null then 1 else 0 end)}) | group_by(.task)) as $by
	| {
		tasks: ($by | length),
		candidates: length,
		"pass@1, %": (([$by[] | (map(.green) | add) / length] | add) / ($by | length) | pct),
		"pass@N, %": (([$by[] | if (map(.green) | add) > 0 then 1 else 0 end] | add) / ($by | length) | pct),
		"дисквалифицировано": (map(select(.dq != null)) | length),
		"таймаутов": (map(select(.timeout)) | length),
		"мин на кандидата, медиана": (map(.secs) | sort | .[length / 2 | floor] / 60 | . * 10 | round / 10),
		"выходных токенов, медиана": (map(.out_tokens // 0) | sort | .[length / 2 | floor])
	}' "$run/candidates.jsonl"
echo
jq -r '"\(.task)\tзелёных \(.green)/\(.n)\tdq \(.dq)\tпобедитель \(.winner_lines // "-") строк (исправление \(.fix_lines))\t\(.wall / 60 | floor) мин"' "$run/tasks.jsonl"
