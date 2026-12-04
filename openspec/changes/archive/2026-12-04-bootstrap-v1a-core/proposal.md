# Proposal

## Why

У проекта OpenFibe утверждён дизайн v2 ([2026-12-03-openfibe-design.md](../../../2026-12-03-openfibe-design.md)), а эксперименты на 4 локальных моделях (150 кандидатов) подтвердили, что связка `3 × Qwen 4 35B-A3B` + кросс-семейный судья Sonnet закрывает `12/12` задач за ~3 мин на задачу. Чтобы разрабатывать дальнейшие возможности OpenFibe (`test_author`, `planner`, `fanout`, `store`, `skills`, `NativeExecutor`) уже через сам `fibe` (dogfooding), нужен минимальный рабочий Bootstrap v1a — прямой запуск роя `fibe run` с честным гейтом и компаратором.

## What Changes

- Вводится library-first ядро `internal/core` (типизированные структуры без CLI/ANSI-зависимостей) и тонкий бинарник `cmd/fibe`.
- Реализуется автоопределение активной локальной модели стенда через `GET /v1/models` с подбором `optimal_jobs` из профиля (`profiles.yaml`) и команда `fibe doctor` для проверки стенда и гейта.
- Реализуется изоляция кандидатов в `git worktree` (и однокоммитный `git archive` для режима бенчмарка), заморозка тестов по SHA-256 и сборка итоговой ветки `fibe/<task-id>` со статусом `READY_FOR_REVIEW`.
- Реализуется протокол гейта `RED → GREEN` (и `regression` для рефакторинга) с немедленной дисквалификацией `DQ_TEST_TAMPERED` при изменении/удалении замороженных тестов.
- Реализуется единый интерфейс `Executor`, его v1a-реализация `CLIExecutor` (`claude -p --bare` на локальном стенде и подписочный `claude -p` для платной полосы) и параллельный прогон `best_of_n` с тремя ортогональными ракурсами (`surgical`, `contract`, `boundary`).
- Реализуется кросс-семейный селектор: дедупликация зелёных патчей, слепой `probe_author` (по файлу на зонд `fibe_probe_NN_test.go`, с сохранением прошедших зондов вторым коммитом) и судья-компаратор `judge` на Sonnet (`--json-schema`, read-only в базовом `worktree`) при `>= 1` уникальном зелёном кандидате с полным отказом от `min(diff_lines)`.
- Реализуется прямой вход `fibe run` (без LLM-планера — для вызова из интерактивной сессии Claude Code / `openspec`), включающий локальный дожим `repair(1)` при `0` зелёных или `judge: all_incomplete` и `+ 1 × Sonnet` кандидата в `--quality`, с сохранением артефактов прогона в `.fibe/runs/<task-id>/`.

Вне скоупа этого change'а (пойдут следующими change'ами через dogfooding): `test_author`, платная `escalate(1)`, `planner` (`fibe plan`/`fibe do`), `fanout → integrate`, SQLite-журнал (`store`), загрузчик `SKILL.md`, `NativeExecutor` (v1b).

## Capabilities

### New Capabilities
- `stand-profiles`: Загрузка конфигов слоями (`~/.config/fibe/` → `.fibe/`), автоопределение активной локальной модели стенда через `/v1/models`, выбор `optimal_jobs` и базовая диагностика `fibe doctor`.
- `git-isolation`: Изолированные `worktree` (и однокоммитные снимки для бенчмарка), сборка результирующей ветки `fibe/<task-id>` (коммит 1 — фикс, опциональный коммит 2 — прошедшие зонды) и очистка временных каталогов.
- `gate-verification`: Предполётная проверка `RED` на базе (для `red_green`) или `GREEN` (для `regression`), SHA-256 манифест замороженных тестов (`DQ_TEST_TAMPERED`) и запуск команды проверки (`build + vet + test`).
- `swarm-execution`: Интерфейс `Executor`, реализация `CLIExecutor` с корректным завершением группы процессов (`Setpgid`), параллельный запуск `best_of_n` с ракурсами `surgical`/`contract`/`boundary` и валидация `Cross-Family Rule`.
- `candidate-selection`: Дедупликация зелёных диффов, опциональный слепой `probe_author` на сложных задачах и кросс-семейный судья-компаратор `judge` (`winner | all_incomplete`) без `min(diff_lines)`.
- `cli-run`: Команда `fibe run` (флаги и YAML-спека задачи), структурированный JSON/текстовый отчёт и сохранение артефактов в `.fibe/runs/<task-id>/`.

### Modified Capabilities

## Impact

- Новые пакеты: `cmd/fibe`, `internal/core/{config,stand,gitx,gate,executor,swarm,selector,run}` (модуль `github.com/openfibe/openfibe`).
- Внешние зависимости v1a: только стандартная библиотека Go + YAML-парсер (`gopkg.in/yaml.v3`); в рантайме — `git`, `go`, `claude` CLI и локальный OpenAI/Anthropic-совместимый стенд.
- Все пакеты ядра покрываются быстрыми тестами на `t.TempDir()` и стабах `Executor` без GPU и сети.
