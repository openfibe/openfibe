# Tasks

## 1. Конфигурация и автоопределение стенда (`config`, `stand`)

- [x] 1.1 Добавить `gopkg.in/yaml.v3` и реализовать `internal/core/config` (слои `~/.config/fibe/` → `.fibe/`, типы `Profile`, `StandModel`, `Config`); проверить юнит-тестами (`go test -count=1 ./internal/core/config`) на переопределение слоёв и отсутствие глобального файла.
- [x] 1.2 Реализовать `internal/core/stand` (`Probe` через `GET /v1/models`, подбор активной модели и `optimal_jobs`, безопасный фолбэк `optimal_jobs=1` с предупреждением для неизвестной модели); проверить юнит-тестами на `httptest.Server` (`go test -count=1 ./internal/core/stand`).

## 2. Изоляция Git и сборка результирующей ветки (`gitx`)

- [x] 2.1 Реализовать `internal/core/gitx`: создание `worktree` в `.fibe/wt/`, режим однокоммитного изолированного снимка (`git archive` + `git init` без будущих веток), извлечение unified-диффа и очистку; проверить тестами на `t.TempDir()` (`go test -count=1 ./internal/core/gitx`), включая проверку отсутствия будущих коммитов в `git log --all` для снимка.
- [x] 2.2 Добавить в `internal/core/gitx` подготовку `frozenBase` (`HEAD` + незакоммиченные/новые `--frozen-tests` из рабочего дерева) и сборку ветки `fibe/<task-id>` без переключения `HEAD` пользователя (коммит 1 — замороженные тесты + чистый дифф победителя, опциональный коммит 2 — прошедшие файлы зондов `fibe_probe_*_test.go`, защита от коллизии имени ветки); проверить тестами (`go test -count=1 ./internal/core/gitx`).

## 3. Протокол гейта и SHA-256 заморозка тестов (`gate`)

- [x] 3.1 Реализовать `internal/core/gate`: построение SHA-256 манифеста существующих `*_test.go`, `testdata/**` и `--frozen-tests`, сверку на модификацию/удаление (`DQ_TEST_TAMPERED`) при допуске новых вспомогательных тестов; проверить тестами на `t.TempDir()` (`go test -count=1 ./internal/core/gate`).
- [x] 3.2 Добавить в `internal/core/gate` запуск команды проверки (`Setpgid: true`, таймаут с `TERM`/`KILL` группы процессов), предполётную проверку `RED` для `red_green` и `GREEN` + запрет пустого диффа для `regression`; проверить тестами (`go test -count=1 ./internal/core/gate`).

## 4. Исполнитель и рой (`executor`, `swarm`)

- [x] 4.1 Реализовать `internal/core/executor`: интерфейс `Executor` (`ExecRequest`, `ExecResult`), общий раннер подпроцессов с `Setpgid` и `CLIExecutor` (сборка аргументов `claude -p --bare` с `ANTHROPIC_BASE_URL` для локального стенда и подписочного `claude -p` с `--json-schema` для платной полосы, разбор JSON-ответа); проверить тестами на фейковом shell-скрипте вместо `claude` (`go test -count=1 ./internal/core/executor`), включая тест отмены по таймауту.
- [x] 4.2 Реализовать `internal/core/swarm`: валидатор инварианта `Cross-Family Rule` (`checker.family != author.family`), семафор слотов по `optimal_jobs`, назначение ракурсов (`surgical`, `contract`, `boundary`) и параллельный прогон `best_of_n` поверх `gitx` + `gate` + `Executor`; проверить тестами на стабе `Executor` (`go test -count=1 ./internal/core/swarm`), включая отказ при совпадении семейств и строго последовательный прогон при `optimal_jobs=1`.

## 5. Селектор кандидатов (`selector`)

- [x] 5.1 Реализовать нормализацию и дедупликацию зелёных диффов в `internal/core/selector`, выбор по приоритету ракурсов (`contract → boundary → surgical`) в `--cheap` и кросс-семейного судью-компаратора `judge` (`Mode: readonly` в базовом `worktree`, анонимизация `Candidate A/B/C`, вызов при `>=1` уникальном зелёном кандидате в `--balanced`/`--quality`, разбор JSON-вердикта `winner | all_incomplete`, строгий запрет `min(diff_lines)`); проверить тестами на стабе `Executor` (`go test -count=1 ./internal/core/selector`).
- [x] 5.2 Добавить в `internal/core/selector` слепой `probe_author` (триггер сложности `>=3` файлов или `>150` строк / `--probes` / `--quality`, генерация по файлу на зонд `fibe_probe_NN_test.go` предпочтительно в `package <pkg>_test` без доступа к патчам кандидатов, независимая проверка компиляции каждого файла и матрица `кандидат × зонд` для `judge`); проверить тестами на `t.TempDir()` и стабе `Executor` (`go test -count=1 ./internal/core/selector`).

## 6. Фасад запуска и тонкий CLI (`run`, `cmd/fibe`)

- [x] 6.1 Реализовать `internal/core/run`: сквозной сценарий `RunTask(ctx, RunSpec) (*RunReport, error)` (preflight стенда → валидатор → `RED` гейт на `frozenBase` → рой с `+1 Sonnet` в `--quality` → селектор → `repair(1)` при 0 зелёных/`all_incomplete` с повторным гейтом и `judge` → ветка `fibe/<id>` → запись артефактов `.fibe/runs/<id>/`); проверить сквозным интеграционным тестом на временном Go-репозитории и стабе `Executor` (`go test -count=1 ./internal/core/run`).
- [x] 6.2 Реализовать `cmd/fibe` с подкомандами `fibe run` (флаги `--spec`, `--pkgs`, `--gate`, `--frozen-tests`, `--gate-mode`, `--cheap|--balanced|--quality`, `--probes`, `--no-keep-probes`, `--json`) и `fibe doctor`, а также пример `.fibe/profiles.yaml`; проверить `go build ./cmd/fibe && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- После завершения и проверки всех задач синхронизировать спеки и заархивировать change через `openspec archive`.
- Выполнить контрольный прогон `fibe run` на реальном стенде с `Qwen 4 35B-A3B` и перейти к следующему change'у через dogfooding.
