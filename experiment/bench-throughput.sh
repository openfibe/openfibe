#!/usr/bin/env bash
# Суммарная скорость генерации модели стенда при 1..4 одновременных запросах
# (прообраз замера `fibe doctor`). Запросы одинаковые, по max_tokens токенов.
#
#   bench-throughput.sh [модель] [max_tokens, 800] [до скольки одновременно, 4]
# Печатает по строке на уровень: одновременно, секунд, токенов, ток/с суммарно, ток/с на запрос.
set -u
url=${INKLING_URL:-http://127.0.0.1:8004}
model=${1:-qwen/qwen3.8-flash-next}; max=${2:-800}; top=${3:-4}
tmp=$(mktemp -d "${TMPDIR:-/tmp}/tput.XXXXXX"); trap 'rm -rf "$tmp"' EXIT
body() { # <номер> — разный текст, чтобы запросы не делили кэш префикса
	jq -cn --arg m "$model" --argjson max "$max" --arg n "$1" '{model:$m, max_tokens:$max, temperature:0.7, stream:false,
		messages:[{role:"user", content:("Вариант \($n). Подробно, по шагам, объясни на Go, как устроен ограничитель частоты запросов на алгоритме token bucket, с кодом и тестами.")}]}'
}
now() { perl -MTime::HiRes=time -e 'printf "%.3f", time'; }
printf 'одновременно\tсек\tтокенов\tток/с всего\tток/с на запрос\n'
for c in $(seq 1 "$top"); do
	t0=$(now)
	for i in $(seq 1 "$c"); do
		curl -s -m 600 "$url/v1/chat/completions" -H 'content-type: application/json' -d "$(body "$c-$i")" >"$tmp/$c-$i.json" &
	done
	wait
	t1=$(now)
	toks=$(cat "$tmp"/"$c"-*.json | jq -s 'map(.usage.completion_tokens // 0) | add')
	perl -e 'my ($c,$s,$t)=@ARGV; printf "%d\t%.1f\t%d\t%.0f\t%.0f\n", $c, $s, $t, $t/$s, $t/$s/$c' "$c" "$(perl -e "print $t1-$t0")" "$toks"
done
