# Design: own-git-config

## §1. `gitx.Run`

```go
// Run запускает git самого fibe в dir. env == nil — окружение процесса.
func Run(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (proc.Result, error)
```

Перед `args` ставятся `-c имя=значение` из списка уровня пакета `ownConfig`, по порядку:

| настройка | значение | зачем |
|---|---|---|
| `core.hooksPath` | `/dev/null` | хуки пользователя и рабочей копии |
| `core.fsmonitor` | `false` | программа |
| `safe.bareRepository` | `explicit` | вложенный bare-репозиторий |
| `commit.gpgSign` | `false` | подпись |
| `color.diff` | `false` | цвет в патче; сильнее `color.ui` |
| `diff.noprefix`, `diff.mnemonicPrefix`, `diff.relative` | `false` | пути в патче |
| `diff.srcPrefix`, `diff.dstPrefix` | `a/`, `b/` | пути в патче |
| `diff.context` | `3` | `git apply` не берёт патч без контекста |
| `diff.orderFile` | `/dev/null` | несуществующий файл — отказ |

Настройки `-c`, которые ставит вызывающий (`user.name`), идут после и остаются. `-c` сильнее и файлов, и `GIT_CONFIG_COUNT` из окружения (проверено на git 2.54). Регистр в именах настроек git не различает. Git старше 2.38 не знает `safe.bareRepository` и пропускает её.

Из окружения (переданного или, при `env == nil`, окружения процесса) `Run` убирает переменные вида `GIT_*_PATHSPECS` — с `GIT_LITERAL_PATHSPECS=1` git читает `:/` и `:(literal)` буквально, и проверка отслеживаемого конфига молча его не находит (ревью `f9f7806`) — и `GIT_DIFF_OPTS`: она сильнее `diff.context`. `PWD` ставится равным абсолютному `dir`. Срез вызывающего не меняется.

**Хуки из настроек** (git 2.54 и новее, `[hook "имя"]`). Перед командой `Run` выполняет в том же каталоге и окружении `git config --null --name-only --get-regexp '^hook\..*\.event$'`; код 1 — хуков нет, другая ошибка — ошибка `Run` вида `list hooks in git config: …` с `Stderr` от git, сама команда не запускается. Для каждого имени добавляется `hook.<имя>.enabled=false`. Эти настройки идут парами `GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n` после переданных пользователем, а не `-c`: в имени бывает `=`. Номер `n` — значение последней `GIT_CONFIG_COUNT` в окружении; пробелы впереди git принимает, поэтому они не в счёт; переменной нет или она пуста — 0. С негодным значением (`abc`, `-1`) git отказывает сам, уже при чтении списка хуков, и это ошибка, а не 0.

Через `Run` идут `Repo.git`, `Repo.gitWithStdin`, `Workspace.git` и четыре прямых вызова: `git apply` в `swarm.go` и `selector.go`, `show-ref` и `rev-parse` в `select.go`. `proc.Run(…, "git", …)` остаётся в коде один, в `gitx.go`: его зовут и `Run`, и чтение списка хуков. `git` инструмента `terminal` — команда модели, о нём §2.

Все команды `diff` в `gitx.go` получают `--no-ext-diff --no-textconv` сразу после `diff`; патч `Workspace.Diff` — ещё и `--binary`; `--no-ext-diff` отключает и `GIT_EXTERNAL_DIFF`.

## §2. `git` чужих процессов в песочнице

`gitx.GuardEnv(ctx, dir, env) ([]string, error)` возвращает `env`, дополненный парами `GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n`: `safe.bareRepository=explicit`, `core.hooksPath=/dev/null`, `core.fsmonitor=false` и `hook.<имя>.enabled=false` для хуков из настроек (§1). Срез вызывающего не меняется. Ошибка чтения настроек — ошибка с текстом git.

- `CLIExecutor.Run`: после `buildInvocation`, при `req.Sandbox != nil || req.IgnoreRepoSettings`, для обеих полос. Ошибка — `prepare git settings for <программа>: …`, процесс не запускается. `sandbox.GitGuardEnv` первого круга удаляется.
- `terminal` (`internal/core/native/tools`): когда задана песочница, а команда — `git` (она одна остаётся на машине). У всех разрешённых подкоманд, кроме `status` (то есть у `git diff`, `git log` и `git show`), сразу после подкоманды ставятся `--no-ext-diff --no-textconv`. Последний флаг у git побеждает, поэтому `hasDangerousFlags` отклоняет у `git` слова с префиксом `--ext-diff` и `--textconv` (сокращений git не принимает — проверено на 2.54).

## §2а. Двоичное содержимое в запросах

`gitx.TextPatch(patch) string`: после строки, равной `GIT binary patch`, строки до следующей `diff --git ` заменяются одной `(binary content omitted)`; патч без такой строки возвращается как есть. Применяется в `buildJudgePrompt` и `advisoryCriticPrompt`; сохраняемые и применяемые патчи остаются полными.

## §3. Тесты

Тесты `executor` берут заготовку запроса из `stand_settings_test.go`: change идёт после `local-lane-stays-local`.

Настройки пользователя задаются файлом через `GIT_CONFIG_GLOBAL`, репозитории — во временных каталогах. Полный путь «заморозка → копия → дифф → ветка» проверяется для каждой настройки и для обеих разновидностей копии.
