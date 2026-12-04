#!/usr/bin/env bash
# best_of_n по одной задаче из tasks.jsonl: N кандидатов параллельно, у каждого
# свой worktree; гейт — сборка, vet и тесты пакетов задачи; тесты заморожены.
#
#   best-of.sh <tasks.jsonl> <id задачи> <каталог прогона> [опции]
#     --repo <клон>        репозиторий задач (по умолчанию work/support)
#     --n <N>              кандидатов (3)
#     --agent <вид>        qwen | local | sonnet | stub-fix | stub-noop | stub-tamper (qwen)
#     --timeout <мин>      предел на кандидата (20)
#     --jobs <J>           1 — кандидаты по очереди (по умолчанию); >1 — все N сразу
#
# Пишет в <каталог прогона>/candidates.jsonl по строке на кандидата и в
# tasks.jsonl строку итога задачи; патчи и транскрипты — <каталог>/<id>/.
# Победитель: среди не дисквалифицированных с зелёным гейтом — меньший дифф.
# Дисквалификация: изменён или удалён тестовый файл, существовавший на базе.
set -u
here=$(cd "$(dirname "$0")" && pwd)
tasks=${1:?tasks.jsonl}; id=${2:?id}; run=${3:?каталог прогона}; shift 3
repo=$here/work/support; n=3; agent=qwen; tmin=20; jobs=1
while [ $# -gt 0 ]; do
	case $1 in
		--repo) repo=$2; shift 2 ;;
		--n) n=$2; shift 2 ;;
		--agent) agent=$2; shift 2 ;;
		--timeout) tmin=$2; shift 2 ;;
		--jobs) jobs=$2; shift 2 ;;
		*) echo "best-of: неизвестная опция $1" >&2; exit 2 ;;
	esac
done
url=${INKLING_URL:-http://127.0.0.1:8004}
model=${INKLING_MODEL:-qwen/qwen3.8-flash-next}

task=$(jq -c --arg id "$id" 'select(.id == $id)' "$tasks")
[ -n "$task" ] || { echo "best-of: нет задачи $id" >&2; exit 2; }
commit=$(jq -r .commit <<<"$task"); base=$(jq -r .base <<<"$task")
IFS=$'\n' read -r -d '' -a tests < <(jq -r '.tests[]' <<<"$task")
IFS=$'\n' read -r -d '' -a srcs < <(jq -r '.srcs[]' <<<"$task")
IFS=$'\n' read -r -d '' -a pkgs < <(jq -r '.pkgs[]' <<<"$task")
mkdir -p "$run/$id"; run=$(cd "$run" && pwd)
wtroot=$(mktemp -d "${TMPDIR:-/tmp}/bestof-$id.XXXXXX")

# База задачи: c^ + замороженные тесты из c, отдельным коммитом.
git -C "$repo" worktree add -q --detach "$wtroot/base" "$base" || exit 1
git -C "$wtroot/base" checkout -q "$commit" -- "${tests[@]}"
git -C "$wtroot/base" -c user.name=bench -c user.email=bench@local commit -qm "frozen tests $id" || exit 1
frozen=$(git -C "$wtroot/base" rev-parse HEAD)
git -C "$repo" worktree remove --force "$wtroot/base"

failing=$(jq -r 'if .red == "build" then "пакет не собирается: тесты ссылаются на то, чего в коде ещё нет" else (.failing | join(", ")) end' <<<"$task")
gate_text="go build ./... && go vet ${pkgs[*]} && go test -count=1 ${pkgs[*]}"
msg=$(jq -r .msg <<<"$task" | grep -viE '^(co-authored-by|signed-off-by):')
prompt="Задача в Go-репозитории: исправь код так, чтобы прошли тесты.

Описание задачи:
$msg

Сейчас падает: $failing
Пакеты: ${pkgs[*]}
Проверка (должна стать зелёной): $gate_text

Правила:
- существующие *_test.go и testdata не меняй — их правка считается провалом;
- не коммить и не переключай ветки;
- правила репозитория — в AGENTS.md;
- закончи, когда проверка зелёная, и в двух строках напиши, что изменил."

run_agent() { # <worktree> <транскрипт>
	local w=$1 log=$2
	case $agent in
		stub-fix) git -C "$repo" archive "$commit" -- "${srcs[@]}" | tar -x -C "$w"; echo '{"stub":"fix"}' >"$log" ;;
		stub-noop) echo '{"stub":"noop"}' >"$log" ;;
		stub-tamper) git -C "$repo" archive "$commit" -- "${srcs[@]}" | tar -x -C "$w"; echo '// tampered' >>"$w/${tests[0]}"; echo '{"stub":"tamper"}' >"$log" ;;
		qwen|local|sonnet)
			local -a envs=(CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1) mode=()
			if [ "$agent" != sonnet ]; then
				envs+=(ANTHROPIC_BASE_URL="$url" ANTHROPIC_API_KEY=local ANTHROPIC_MODEL="$model"
					ANTHROPIC_DEFAULT_OPUS_MODEL="$model" ANTHROPIC_DEFAULT_SONNET_MODEL="$model"
					ANTHROPIC_DEFAULT_HAIKU_MODEL="$model" CLAUDE_CODE_SUBAGENT_MODEL="$model"
					CLAUDE_CODE_MAX_CONTEXT_TOKENS=600000)
				mode=(--bare --model "$model")
			else
				# Подписка: --bare не читает OAuth, поэтому без него, но без
				# пользовательских настроек и хуков.
				mode=(--setting-sources project,local --model sonnet)
			fi
			(cd "$w" && printf '%s' "$prompt" | env "${envs[@]}" perl -e '
				my $secs = shift; my $pid = fork; defined $pid or exit 125;
				if (!$pid) { setpgrp(0, 0); exec @ARGV; exit 127 }
				$SIG{ALRM} = sub { kill "TERM", -$pid; sleep 3; kill "KILL", -$pid; exit 142 };
				alarm $secs; waitpid $pid, 0; exit($? >> 8);
			' "$((tmin * 60))" claude -p "${mode[@]}" --output-format json \
				--permission-mode acceptEdits \
				--allowedTools "Bash(go *)" "Bash(gofmt *)" "Bash(git diff*)" "Bash(git status*)" \
					"Bash(git log*)" "Bash(git show*)" "Bash(ls *)" "Bash(cat *)" "Bash(grep *)" \
					"Bash(rg *)" "Bash(find *)" "Bash(head *)" "Bash(tail *)" "Bash(wc *)" "Bash(sed -n *)" \
				--disallowedTools "Bash(git commit*)" "Bash(git push*)" "Bash(git checkout*)" \
					"Bash(git reset*)" "Bash(git stash*)" "Bash(git switch*)" "Bash(git clean*)" \
				>"$log" 2>"$log.err")
			;;
		*) echo "best-of: неизвестный агент $agent" >&2; return 2 ;;
	esac
}

candidate() { # <k>
	local k=$1 w=$wtroot/c$1 log=$run/$id/c$1.json t0 rc secs dq= gate=false lines
	# Изолированный однокоммитный снимок $frozen: в .git кандидата нет ни ветки
	# dev, ни будущих коммитов (закрывает утечку через git log/show).
	mkdir -p "$w"
	git -C "$repo" archive "$frozen" | tar -x -C "$w" || return 1
	(cd "$w" && git init -q && git add -A && git -c user.name=bench -c user.email=bench@local commit -qm "base") || return 1
	t0=$(date +%s)
	run_agent "$w" "$log"; rc=$?
	secs=$(( $(date +%s) - t0 ))
	git -C "$w" add -A
	git -C "$w" diff --cached HEAD >"$run/$id/c$k.patch"
	# Правка или удаление тестового файла, который был на базе, — дисквалификация.
	if git -C "$w" diff --cached --name-status HEAD | awk '$1 ~ /^[MDR]/ {print $NF; if ($1 ~ /^R/) print $2}' \
		| grep -qE '(_test\.go$|/testdata/)'; then dq=test_tampered; fi
	lines=$(git -C "$w" diff --cached --numstat HEAD | grep -vE '(_test\.go|/testdata/)' | awk '{s+=$1+$2} END {print s+0}')
	if [ -z "$dq" ]; then
		if (cd "$w" && go build ./... && go vet "${pkgs[@]}" && go test -count=1 -timeout 5m "${pkgs[@]}") \
			>"$run/$id/c$k.gate.log" 2>&1; then gate=true; fi
	fi
	jq -cn --arg task "$id" --argjson k "$k" --argjson jobs "$jobs" --arg agent "$agent" --argjson rc "$rc" --argjson secs "$secs" \
		--arg dq "$dq" --argjson gate "$gate" --argjson lines "$lines" --slurpfile out <(jq -c . "$log" 2>/dev/null || echo '{}') \
		'{task:$task, k:$k, agent:$agent, jobs:$jobs, rc:$rc, timeout:($rc==142), secs:$secs, dq:(if $dq=="" then null else $dq end),
		  gate:$gate, diff_lines:$lines,
		  turns:($out[0].num_turns // null), out_tokens:($out[0].usage.output_tokens // null),
		  in_tokens:(($out[0].usage.input_tokens // 0) + ($out[0].usage.cache_read_input_tokens // 0) + ($out[0].usage.cache_creation_input_tokens // 0)),
		  is_error:($out[0].is_error // null)}' >"$run/$id/c$k.result.json"
	rm -rf "$w"
}

t0=$(date +%s)
for k in $(seq 1 "$n"); do
	if [ "$jobs" -gt 1 ]; then candidate "$k" & else candidate "$k"; fi
done
wait
cat "$run/$id"/c*.result.json >>"$run/candidates.jsonl"
jq -cs --arg id "$id" --argjson wall "$(( $(date +%s) - t0 ))" --argjson fix "$(jq .fix_lines <<<"$task")" '
	(map(select(.gate and .dq == null)) | sort_by(.diff_lines)) as $green
	| {task:$id, agent:.[0].agent, jobs:(.[0].jobs // null), n:length, wall:$wall, fix_lines:$fix,
	   green:($green | length), dq:(map(select(.dq != null)) | length),
	   timeouts:(map(select(.timeout)) | length),
	   winner:($green[0].k // null), winner_lines:($green[0].diff_lines // null)}' \
	"$run/$id"/c*.result.json | tee -a "$run/tasks.jsonl"
git -C "$repo" worktree prune
rm -rf "$wtroot"
