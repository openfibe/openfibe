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

Из окружения (переданного или, при `env == nil`, окружения процесса) `Run` убирает переменные вида `GIT_*_PATHSPECS`: с `GIT_LITERAL_PATHSPECS=1` git читает `:/` и `:(literal)` буквально, и проверка отслеживаемого конфига молча его не находит (ревью `f9f7806`). Срез вызывающего не меняется.

Через `Run` идут `Repo.git`, `Repo.gitWithStdin`, `Workspace.git` и четыре прямых вызова: `git apply` в `swarm.go` и `selector.go`, `show-ref` и `rev-parse` в `select.go`. `proc.Run(…, "git", …)` в коде остаётся только внутри `gitx.Run`; `git` инструмента `terminal` (`internal/core/native/tools`) — команда модели, не `fibe`, он не меняется.

Все команды `diff` в `gitx.go` получают `--no-ext-diff --no-textconv` сразу после `diff`; `--no-ext-diff` отключает и `GIT_EXTERNAL_DIFF`.

## §2. `claude` в песочнице

`internal/core/sandbox/sandbox.go`: `func GitGuardEnv() []string` возвращает `GIT_CONFIG_COUNT=n+1`, `GIT_CONFIG_KEY_n=safe.bareRepository`, `GIT_CONFIG_VALUE_n=explicit`, где `n` — значение `GIT_CONFIG_COUNT` в окружении `fibe`, а если оно пусто, не число или отрицательное — `0`. Так настройки, переданные пользователем этим же способом, остаются.

`buildInvocation` добавляет её в конец окружения при `req.Sandbox != nil || req.IgnoreRepoSettings`, для обеих полос.

## §3. Тесты

Тесты `executor` берут заготовку запроса из `stand_settings_test.go`: change идёт после `local-lane-stays-local`.

Настройки пользователя задаются файлом через `GIT_CONFIG_GLOBAL`, репозитории — во временных каталогах. Полный путь «заморозка → копия → дифф → ветка» проверяется для каждой настройки и для обеих разновидностей копии.
