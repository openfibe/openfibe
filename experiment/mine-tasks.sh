#!/usr/bin/env bash
# Отбирает задачи для эксперимента из истории репозитория.
#
#   mine-tasks.sh <репозиторий> <выход.jsonl> [сколько задач, 25] [сколько коммитов смотреть, 400]
#
# Задача = коммит-исправление c (сообщение с «fix», не merge), в котором:
#   - 1–4 изменённых не-тестовых .go-файла и хотя бы один *_test.go;
#   - go.mod/go.sum не трогались, тестовые файлы не удалялись;
#   - прочие файлы — только *.md, openspec/**, docs/** (их агенту не дают).
# База задачи = c^ плюс тестовые файлы из c («замороженный тест»). Задача
# годится, только если на базе тесты пакетов красные, а на c — зелёные.
# Пакеты гейта = каталоги тестовых и исходных файлов c.
# Окружение: GREP (шаблон сообщения, "fix"), MAXSRC (макс. исходных файлов, 4),
# MINLINES (мин. строк изменений в исходниках, 0).
set -u
repo=${1:?репозиторий}; out=${2:?выход}; want=${3:-25}; scan=${4:-400}
repo=$(cd "$repo" && pwd)
wt=$(mktemp -d "${TMPDIR:-/tmp}/mine-wt.XXXXXX"); rmdir "$wt"
cleanup() { git -C "$repo" worktree remove --force "$wt" >/dev/null 2>&1; }
trap cleanup EXIT
: >"$out"
found=0

gotest() { # <каталог> <пакеты...> → печатает JSON-строки go test
	local d=$1; shift
	(cd "$d" && go test -json -count=1 -timeout 5m "$@" 2>/dev/null)
}

for c in $(git -C "$repo" log --no-merges -i --grep="${GREP:-fix}" --format=%H -n "$scan" dev); do
	[ "$found" -ge "$want" ] && break
	ns=$(git -C "$repo" show --name-status --format= "$c")
	echo "$ns" | grep -qE '^D.*_test\.go$' && continue
	echo "$ns" | awk '{print $NF}' | grep -qE '(^|/)go\.(mod|sum)$' && continue
	files=$(echo "$ns" | awk '{print $NF}')
	other=$(echo "$files" | grep -vE '\.go$' | grep -vE '(^openspec/|^docs/|\.md$|/testdata/)' | grep -c .)
	[ "$other" -eq 0 ] || continue
	tests=$(echo "$files" | grep -E '(_test\.go$|/testdata/)')
	srcs=$(echo "$files" | grep -E '\.go$' | grep -vE '_test\.go$' | grep -v '/testdata/')
	nt=$(echo "$tests" | grep -c .); ns_=$(echo "$srcs" | grep -c .)
	{ [ "$nt" -ge 1 ] && [ "$ns_" -ge 1 ] && [ "$ns_" -le "${MAXSRC:-4}" ]; } || continue
	lines=$(git -C "$repo" diff --numstat "$c^" "$c" -- $srcs | awk '{s+=$1+$2} END {print s+0}')
	[ "$lines" -ge "${MINLINES:-0}" ] || continue
	pkgs=$(printf '%s\n%s\n' "$tests" "$srcs" | grep -v '/testdata/' | xargs -n1 dirname | sort -u | sed 's|^|./|')
	short=${c:0:8}

	cleanup
	git -C "$repo" worktree add -q --detach "$wt" "$c^" 2>/dev/null || continue
	# shellcheck disable=SC2086
	git -C "$wt" checkout "$c" -- $tests 2>/dev/null || continue
	# shellcheck disable=SC2086
	red=$(gotest "$wt" $pkgs)
	if [ "$(echo "$red" | jq -s '[.[] | select(.Action=="fail")] | length' 2>/dev/null)" = 0 ] && echo "$red" | grep -q '"Action":"pass"'; then
		echo "$short: на базе зелёно — пропуск" >&2; continue
	fi
	failing=$(echo "$red" | jq -rs '[.[] | select(.Action=="fail" and .Test != null) | .Test | split("/")[0]] | unique | join(",")' 2>/dev/null)
	kind=test; [ -n "$failing" ] || kind=build
	git -C "$wt" checkout -q --detach "$c" 2>/dev/null
	# shellcheck disable=SC2086
	green=$(gotest "$wt" $pkgs)
	if [ "$(echo "$green" | jq -s '[.[] | select(.Action=="fail")] | length' 2>/dev/null)" != 0 ] || ! echo "$green" | grep -q '"Action":"pass"'; then
		echo "$short: на исправлении не зелёно — пропуск" >&2; continue
	fi
	jq -cn --arg id "$short" --arg commit "$c" --arg base "$(git -C "$repo" rev-parse "$c^")" \
		--arg msg "$(git -C "$repo" log -1 --format=%B "$c")" \
		--arg tests "$tests" --arg srcs "$srcs" --arg pkgs "$pkgs" \
		--arg kind "$kind" --arg failing "$failing" \
		--argjson fixlines "$(git -C "$repo" diff --numstat "$c^" "$c" -- $srcs | awk '{s+=$1+$2} END {print s+0}')" \
		'{id:$id, commit:$commit, base:$base, msg:$msg,
		  tests:($tests|split("\n")|map(select(.!=""))),
		  srcs:($srcs|split("\n")|map(select(.!=""))),
		  pkgs:($pkgs|split("\n")|map(select(.!=""))),
		  red:$kind, failing:($failing|split(",")|map(select(.!=""))), fix_lines:$fixlines}' >>"$out"
	found=$((found + 1))
	echo "$short: годится ($kind, $failing) [$found/$want]" >&2
done
echo "отобрано: $found → $out" >&2
