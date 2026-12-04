# Design

## Context

Мотивация и границы Bootstrap v1a описаны в `proposal.md`, а общие инварианты продукта — в `2026-12-03-openfibe-design.md` и `AGENTS.md`. Этот документ фиксирует технические решения для первых 6 пакетов ядра (`internal/core`) и тонкого CLI (`cmd/fibe`), достаточных для запуска `fibe run` и перехода к dogfooding'у на `Qwen 4 35B-A3B` + `Claude Sonnet`.

## Goals / Non-Goals

**Goals:**
- Разделить детерминированное ядро (`internal/core`) и тонкий CLI (`cmd/fibe`), чтобы все структуры отчётов, кандидатов, диффов и вердиктов были типизированы (контракт для GUI v2 и JSON-вывода в Claude Code).
- Обеспечить 100% тестируемость ядра на `t.TempDir()` и фейковом `Executor` без GPU, без сети и без установленного `claude` CLI.
- Реализовать `CLIExecutor` так, чтобы его поведение воспроизводило проверенную в `experiment/best-of.sh` стабильность (`claude -p --bare` + `Setpgid` + закрытая утечка истории git).

**Non-Goals:**
- Реализация `NativeExecutor`, SQLite-журнала, `planner`, `test_author`, `repair`/`escalate`, `fanout` и загрузчика `SKILL.md` (пойдут отдельными change'ами уже через `fibe run`).
- Построение собственного парсера Go AST для дедупликации (достаточно нормализации unified-диффа по `gofmt` / игнорированию пустых строк и комментариев).

## Decisions

### 1. Раскладка пакетов `internal/core`
```
cmd/fibe/                    — парсинг флагов (stdlib flag/subcommands), печать отчёта/JSON
internal/core/
  config/                    — загрузка ~/.config/fibe/ + .fibe/ (profiles.yaml, config.yaml)
  stand/                     — HTTP-клиент GET /v1/models, подбор активного профиля и optimal_jobs
  gitx/                      — worktree, git-archive снимки, создание ветки fibe/<id> с 1–2 коммитами
  gate/                      — SHA-256 манифест замороженных тестов, проверка RED/GREEN, запуск команды
  executor/                  — интерфейс Executor + CLIExecutor (claude -p, Setpgid, парсинг JSON)
  swarm/                     — валидатор Cross-Family, семафор слотов, 3 ракурса, оркестрация best_of_n
  selector/                  — дедупликация патчей, слепой probe_author, кросс-семейный judge (--json-schema)
  run/                       — фасад RunTask(ctx, RunSpec) (*RunReport, error) + запись .fibe/runs/<id>/
```
*Альтернатива:* один плоский пакет `internal/fibe`. Отвергнута: при последующем dogfooding'е через `fibe run` локальные кандидаты работают значительно точнее на небольших пакетах с чёткими границами и быстрым `go test ./internal/core/<pkg>`.

### 2. Минимальные внешние зависимости
В v1a подключается только `gopkg.in/yaml.v3`. Парсинг CLI-аргументов — на `flag.FlagSet` из стандартной библиотеки (переезд на cobra не нужен для 2 подкоманд `run` и `doctor`).

### 3. Контракт `Executor` (общий для v1a и v1b)
```go
type Mode string // "implement", "readonly", "test_only"

type ExecRequest struct {
    WorkDir      string
    Prompt       string
    SystemAppend string
    Profile      config.Profile
    Mode         Mode
    JSONSchema   string        // опционально для judge
    Timeout      time.Duration
}

type ExecResult struct {
    ExitCode         int
    TimedOut         bool
    Duration         time.Duration
    RawOutput        []byte
    StructuredOutput json.RawMessage
    Turns            int
    InputTokens      int
    OutputTokens     int
}
```
Такой интерфейс позволяет в v1b подставить `NativeExecutor` без изменения ни одной строки в `swarm`, `selector` и `run`.

### 4. Изоляция рабочих копий, `frozenBase` и закрытие утечки истории
- В обычном режиме работы на живом репозитории `gitx` создаёт синтетический базовый коммит `frozenBase` поверх `HEAD` с состоянием незакоммиченных/новых `--frozen-tests` из рабочего дерева, гоняет на нём предполётный `RED`, ответвляет кандидатов через `git worktree add --detach` в `.fibe/wt/<task-id>-c<k>/`, а при сборке итоговой ветки `fibe/<task-id>` коммит 1 включает и замороженные тесты, и чистый дифф победителя.
- В режиме `IsolatedSnapshot: true` (для бенчмарка и тестов) `gitx` экспортирует `frozenBase` через `git archive` + `git init` в один коммит `base`, полностью отрезая историю веток.

### 5. Контракт `judge` (`--json-schema`) и слепых зондов
- Судья запускается в `Mode: readonly` (`Read`/`Grep`/`Glob`, без `Edit`/`Write`) внутри базового `worktree`, чтобы видеть код вокруг хунков диффа. В `--balanced`/`--quality` вызывается при `>= 1` уникальном зелёном кандидате; в `--cheap` выбор детерминированный по приоритету ракурсов `contract → boundary → surgical` (`UNJUDGED`).
- Судье передаются анонимизированные метки `A`, `B`, `C` с привязкой к индексу кандидата внутри `selector`.
- Схема ответа `judge`:
  - `verdict`: `"winner" | "all_incomplete"`
  - `winner`: `"A" | "B" | "C" | ""`
  - `candidates`: массив `{id, status: "complete"|"incomplete"|"buggy", defects: []string}`
  - `summary`: краткое обоснование выбора.
- Слепые зонды генерируются по одному файлу на сценарий (`fibe_probe_NN_test.go`, предпочтительно во внешнем пакете `package <pkg>_test`). Каждый файл проверяется на компиляцию и прохождение отдельно по каждому зелёному кандидату, чтобы одна ошибка компиляции не отбрасывала остальные зонды.

### 6. Управление дочерними процессами на macOS / Linux
Все вызовы `git`, `go` и `claude` запускаются через общий хелпер с `SysProcAttr{Setpgid: true}`. При срабатывании `ctx.Done()` посылается `SIGTERM` в `-pid`, ждётся 3 секунды, затем `SIGKILL` в `-pid`.

## Risks / Trade-offs

- [Риск: утечка сырого `<tool_call>` у локальной модели, как 1/36 у `Qwen 4 35B-A3B`] → В v1a это безопасно перекрывается `best_of_3` (оставшиеся 2 кандидата доходят до зелёного гейта); в `ExecResult` фиксируется `diff_lines == 0 && gate == false` для прозрачности в отчёте.
- [Риск: слепой `probe_author` обращается к приватным функциям] → Промпт `probe_author` явно ограничивает тесты публичным API пакета и поведением из задачи; нескомпилированные файлы зондов изолируются и отбрасываются.
- [Риск: конфликт имён веток `fibe/<task-id>` при повторном запуске] → `task-id` включает короткий суффикс времени/хэша, а при коллизии `gitx` возвращает явную ошибку вместо перезаписи чужой ветки.
