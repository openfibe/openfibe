# Design: sandbox-repo-trust

## §1. Что задал слой репозитория

`config.Config` получает два поля, которые заполняет `Load` и которых нет в YAML и JSON (`yaml:"-" json:"-"`):

- `RepoDir string` — каталог, чей `.fibe/profiles.yaml` прочитан (пусто, если файла нет);
- `RepoExec []string` — поля слоя репозитория, которые решают, что запускать и куда отправлять код: `profiles.<имя>.program` и `profiles.<имя>.base_url` с непустым значением, по возрастанию.

## §2. Отслеживается ли файл

`func (r *Repo) TracksFibeConfig(ctx context.Context) (bool, error)` в `gitx`: `r.Root` бывает подкаталогом рабочего дерева, поэтому сначала в нём берутся `git rev-parse --show-toplevel` (корень) и `git rev-parse --show-prefix` (приставка: пусто или `sub/dir/`), двумя командами; у вывода отрезается один завершающий перевод строки. Затем `git ls-files -z --full-name -- :/` — все пути индекса от корня. Отбора по имени нет: git сравнивает имена побайтно, в лучшем случае без регистра ASCII, а `ls-files` без `:/` из каталога `Sub` не показывает пути, записанные как `sub/…` (ревью `cf50ce0`). `true`, если среди путей есть хотя бы один:

- в котором частей на одну больше, чем в приставке (ссылка или подмодуль): равен `<приставка>.fibe` без учёта регистра (`strings.EqualFold`) или на диске это тот же файл;
- в котором частей на две больше: то же для `<приставка>.fibe/profiles.yaml`.

Тот же файл — `os.Lstat` обоих путей от корня и `os.SameFile`. Пути другой глубины не проверяются и `Lstat` для них не вызывается. Отслеживаемый путь, которого на диске нет, сверяется только по имени. Если нет на диске `.fibe` или `.fibe/profiles.yaml` (`os.ErrNotExist`), сверять не с чем — остаётся имя; другая ошибка их `Lstat` возвращается.

Ошибка любой из трёх команд git — `check whether .fibe/profiles.yaml is tracked: %w (%s)`, ошибка `Lstat` — `check whether .fibe/profiles.yaml is tracked: %w`.

## §3. Проверка

`func CheckSandbox(ctx context.Context, env sandbox.Env, cfg *config.Config) error` в `internal/core/run`:

1. `env == nil` — `nil`;
2. `checkRepoTrust(ctx, cfg)`;
3. `env.Check(ctx)`.

`checkRepoTrust`: `cfg == nil` или пустой `RepoExec` — `nil` (git не запускается); ошибка `TracksFibeConfig` — она же; отслеживается — ошибка

`.fibe/profiles.yaml is tracked by git and sets <поля через запятую>: move the profile to the shared config (~/.config/fibe/profiles.yaml) or untrack the file`.

Вызовы `Sandbox.Check(ctx)` в `RunTask`, `DoTask`, `Doctor` и `bench.Run` заменяются на `CheckSandbox` с конфигом прогона; обёртки ошибок (`fibe run: sandbox: %w` и т. д.) прежние. `SelectTask` при `report.Sandbox != nil` вызывает `checkRepoTrust(ctx, spec.Config)` сразу после разбора отчёта и проверки статуса, до чтения патчей; ошибка — `fibe select %s: sandbox: %w`. Сама песочница в `fibe select` не нужна и не проверяется.

## §4. Источники настроек `claude`

`ExecRequest` получает поле `IgnoreRepoSettings bool`. В `buildInvocation`, ветка не `KindLocalStand`: при `req.Sandbox != nil || req.IgnoreRepoSettings` — `--setting-sources` с пустой строкой отдельным аргументом, иначе `project,local`. Ветка `KindLocalStand`: при том же условии сразу после `--bare` добавляется `--setting-sources` с пустой строкой, иначе флага нет, как прежде. `--bare` не читает хуки и `.mcp.json`, но раздел `env` из `.claude/settings.json` и `.claude/settings.local.json` репозитория применяет; с пустым списком — нет (проверено 2026-12-10 на `claude` 2.1.322 с двумя серверами-заглушками). Значение `user` тоже закрывает `env`, но приносит разрешения пользователя (proposal, решение 5).

Поле ставят два вызова, у которых песочницы в запросе нет:

- `buildPlan`: `PlanSpec.IgnoreRepoSettings`, его выставляет `DoTask` при `spec.Sandbox != nil`;
- `selector.Judge`: `JudgeOptions.IgnoreRepoSettings`, его выставляет `SelectTask` при `report.Sandbox != nil`.

## §5. Тесты

`git` — настоящий, на `t.TempDir()`; `claude` и контейнер не запускаются: аргументы проверяются через `buildInvocation`, среда — заглушка. `TestCLISandboxReadOnlyUnchanged` сравнивал все аргументы режима только чтения с песочницей и без; теперь он сравнивает списки инструментов.
