# Design: sandbox-repo-trust

## §1. Что задал слой репозитория

`config.Config` получает два поля, которые заполняет `Load` и которых нет в YAML и JSON (`yaml:"-" json:"-"`):

- `RepoDir string` — каталог, чей `.fibe/profiles.yaml` прочитан (пусто, если файла нет);
- `RepoExec []string` — поля слоя репозитория, которые решают, что запускать и куда отправлять код: `profiles.<имя>.program` и `profiles.<имя>.base_url` с непустым значением, по возрастанию.

## §2. Отслеживается ли файл

`func (r *Repo) TracksFibeConfig(ctx context.Context) (bool, error)` в `gitx`: `git ls-files -z -- ":(icase).fibe"` в `r.Root`; `true`, если среди путей есть (без учёта регистра, `strings.EqualFold`) `.fibe` (ссылка или подмодуль) или `.fibe/profiles.yaml`. Ошибка git возвращается (`check whether .fibe/profiles.yaml is tracked: %w (%s)`).

## §3. Проверка

`func CheckSandbox(ctx context.Context, env sandbox.Env, cfg *config.Config) error` в `internal/core/run`:

1. `env == nil` — `nil`;
2. `checkRepoTrust(ctx, cfg)`;
3. `env.Check(ctx)`.

`checkRepoTrust`: `cfg == nil` или пустой `RepoExec` — `nil` (git не запускается); ошибка `TracksFibeConfig` — она же; отслеживается — ошибка

`.fibe/profiles.yaml is tracked by git and sets <поля через запятую>: move the profile to the shared config (~/.config/fibe/profiles.yaml) or untrack the file`.

Вызовы `Sandbox.Check(ctx)` в `RunTask`, `DoTask`, `Doctor` и `bench.Run` заменяются на `CheckSandbox` с конфигом прогона; обёртки ошибок (`fibe run: sandbox: %w` и т. д.) прежние. `SelectTask` при `report.Sandbox != nil` вызывает `checkRepoTrust(ctx, spec.Config)` сразу после разбора отчёта и проверки статуса, до чтения патчей; ошибка — `fibe select %s: sandbox: %w`. Сама песочница в `fibe select` не нужна и не проверяется.

## §4. Источники настроек `claude`

`ExecRequest` получает поле `IgnoreRepoSettings bool`. В `buildInvocation`, ветка не `KindLocalStand`: при `req.Sandbox != nil || req.IgnoreRepoSettings` — `--setting-sources` с пустой строкой отдельным аргументом, иначе `project,local`. Локальная полоса идёт с `--bare`, она хуки и `.mcp.json` не читает (проверено) и не меняется.

Поле ставят два вызова, у которых песочницы в запросе нет:

- `buildPlan`: `PlanSpec.IgnoreRepoSettings`, его выставляет `DoTask` при `spec.Sandbox != nil`;
- `selector.Judge`: `JudgeOptions.IgnoreRepoSettings`, его выставляет `SelectTask` при `report.Sandbox != nil`.

## §5. Тесты

`git` — настоящий, на `t.TempDir()`; `claude` и контейнер не запускаются: аргументы проверяются через `buildInvocation`, среда — заглушка. `TestCLISandboxReadOnlyUnchanged` сравнивал все аргументы режима только чтения с песочницей и без; теперь он сравнивает списки инструментов.
