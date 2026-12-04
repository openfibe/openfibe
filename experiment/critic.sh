#!/usr/bin/env bash
# Критик после зелёного гейта: читает задачу и готовое решение в worktree и ищет,
# чем решение не выполняет задачу (тесты этого не ловят). Только чтение.
#
#   critic.sh <tasks.jsonl> <каталог прогона> [опции]
#     --repo <клон>        репозиторий задач (work/support)
#     --target winner|reference|both   что ревьюить (both):
#                          winner — патч победителя прогона;
#                          reference — настоящее исправление (заведомо хорошее:
#                          любая находка серьёзности high — ложная тревога)
#     --model <id>         модель стенда (INKLING_MODEL или qwen/qwen3.8-flash-next)
#     --out <файл>         куда писать (<каталог прогона>/critic-<модель>.jsonl)
#     --timeout <мин>      предел на ревью (10)
#     --par <P>            ревью параллельно (1)
#     --only <id,id,…>     только эти задачи
# Уже посчитанные пары (задача, цель) в выходном файле пропускаются.
set -u
here=$(cd "$(dirname "$0")" && pwd)
tasks=${1:?tasks.jsonl}; run=${2:?каталог прогона}; shift 2
# Абсолютные пути: git apply и claude работают из worktree.
run=$(cd "$run" && pwd); tasks=$(cd "$(dirname "$tasks")" && pwd)/$(basename "$tasks")
repo=$here/work/support; target=both; model=${INKLING_MODEL:-qwen/qwen3.8-flash-next}; out=; tmin=10; par=1; only=
while [ $# -gt 0 ]; do
	case $1 in
		--repo) repo=$2; shift 2 ;;
		--target) target=$2; shift 2 ;;
		--model) model=$2; shift 2 ;;
		--out) out=$2; shift 2 ;;
		--timeout) tmin=$2; shift 2 ;;
		--par) par=$2; shift 2 ;;
		--only) only=$2; shift 2 ;;
		*) echo "critic: неизвестная опция $1" >&2; exit 2 ;;
	esac
done
url=${INKLING_URL:-http://127.0.0.1:8004}
[ -n "$out" ] || out=$run/critic-$(basename "$model").jsonl
touch "$out"
schema='{"type":"object","properties":{
  "verdict":{"type":"string","enum":["ok","gaps"]},
  "findings":{"type":"array","items":{"type":"object","properties":{
     "severity":{"type":"string","enum":["high","low"]},
     "text":{"type":"string"}},"required":["severity","text"]}}},
  "required":["verdict","findings"]}'

spawn() { # то же, что review, но не больше $par одновременно
	while [ "$(jobs -rp | wc -l)" -ge "$par" ]; do sleep 1; done
	review "$@" &
}

review() { # <id> <цель> <патч-файл> <база>
	local id=$1 tgt=$2 patch=$3 base=$4 w t0 rc res msg prompt
	grep -q "\"task\":\"$id\",\"target\":\"$tgt\".*\"verdict\":\"" "$out" && return 0
	w=$(mktemp -d "${TMPDIR:-/tmp}/critic-$id.XXXXXX"); rmdir "$w"
	git -C "$repo" worktree add -q --detach "$w" "$base" || return 1
	git -C "$w" apply --whitespace=nowarn "$patch" || { echo "critic: $id/$tgt — патч не лёг" >&2; git -C "$repo" worktree remove --force "$w"; return 1; }
	msg=$(jq -r --arg id "$id" 'select(.id == $id) | .msg' "$tasks" | grep -viE '^(co-authored-by|signed-off-by):')
	prompt="Ты ревьюер изменения в Go-репозитории. Исполнитель решал задачу ниже; изменения не закоммичены — их показывает git diff HEAD. Тесты пакетов уже зелёные, искать падения тестов не нужно.

Задача:
$msg

Найди, чем изменение НЕ выполняет задачу полностью или что оно ломает: пропущенный случай из задачи, неверный порядок действий, утечку ресурса или контекста, нарушение правил из AGENTS.md, поведение, которое тесты не проверяют. Читай код вокруг изменения. Стиль, имена и комментарии — не находки.

severity high — решение не выполняет задачу или ломает поведение; low — замечание, не мешающее принять. Если серьёзных находок нет — verdict ok."
	t0=$(date +%s)
	res=$(cd "$w" && printf '%s' "$prompt" | env CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 \
		ANTHROPIC_BASE_URL="$url" ANTHROPIC_API_KEY=local ANTHROPIC_MODEL="$model" \
		ANTHROPIC_DEFAULT_OPUS_MODEL="$model" ANTHROPIC_DEFAULT_SONNET_MODEL="$model" \
		ANTHROPIC_DEFAULT_HAIKU_MODEL="$model" CLAUDE_CODE_SUBAGENT_MODEL="$model" \
		CLAUDE_CODE_MAX_CONTEXT_TOKENS=600000 \
		perl -e '
			my $secs = shift; my $pid = fork; defined $pid or exit 125;
			if (!$pid) { setpgrp(0, 0); exec @ARGV; exit 127 }
			$SIG{ALRM} = sub { kill "TERM", -$pid; sleep 3; kill "KILL", -$pid; exit 142 };
			alarm $secs; waitpid $pid, 0; exit($? >> 8);
		' "$((tmin * 60))" claude -p --bare --model "$model" --output-format json --json-schema "$schema" \
			--allowedTools Read Grep Glob "Bash(git diff*)" "Bash(git log*)" "Bash(git show*)" "Bash(ls *)" "Bash(cat *)" "Bash(grep *)" \
			--disallowedTools Edit Write NotebookEdit "Bash(git checkout*)" "Bash(git reset*)" 2>/dev/null)
	rc=$?
	r=$(jq -c . <<<"$res" 2>/dev/null); [ -n "$r" ] || r='{}'
	jq -cn --arg task "$id" --arg target "$tgt" --arg model "$model" --argjson rc "$rc" \
		--argjson secs "$(( $(date +%s) - t0 ))" --argjson r "$r" \
		'{task:$task, target:$target, model:$model, rc:$rc, secs:$secs,
		  verdict:($r.structured_output.verdict // null),
		  high:([$r.structured_output.findings[]? | select(.severity=="high")] | length),
		  findings:($r.structured_output.findings // null),
		  turns:($r.num_turns // null)}' | tee -a "$out" | jq -c '{task, target, verdict, high, secs}'
	git -C "$repo" worktree remove --force "$w"
}

for row in $(jq -c '{task, winner}' "$run/tasks.jsonl"); do
	id=$(jq -r .task <<<"$row"); k=$(jq -r .winner <<<"$row")
	if [ -n "$only" ]; then case ",$only," in *",$id,"*) ;; *) continue ;; esac; fi
	t=$(jq -c --arg id "$id" 'select(.id == $id)' "$tasks")
	commit=$(jq -r .commit <<<"$t"); base=$(jq -r .base <<<"$t")
	# База ревью = c^ + замороженные тесты (как у кандидатов).
	frozen=$(git -C "$repo" log --all --format='%H %s' | awk -v s="frozen tests $id" '$0 ~ s {print $1; exit}')
	if [ -z "$frozen" ]; then
		w=$(mktemp -d "${TMPDIR:-/tmp}/critic-base.XXXXXX"); rmdir "$w"
		git -C "$repo" worktree add -q --detach "$w" "$base"
		git -C "$w" checkout -q "$commit" -- $(jq -r '.tests[]' <<<"$t")
		git -C "$w" -c user.name=bench -c user.email=bench@local commit -qm "frozen tests $id"
		frozen=$(git -C "$w" rev-parse HEAD); git -C "$repo" worktree remove --force "$w"
	fi
	if [ "$target" != reference ] && [ "$k" != null ]; then
		spawn "$id" winner "$run/$id/c$k.patch" "$frozen"
	fi
	if [ "$target" != winner ]; then
		ref=$(mktemp "${TMPDIR:-/tmp}/ref-$id.XXXXXX")
		git -C "$repo" diff "$base" "$commit" -- $(jq -r '.srcs[]' <<<"$t") >"$ref"
		spawn "$id" reference "$ref" "$frozen"
	fi
done
wait
git -C "$repo" worktree prune
