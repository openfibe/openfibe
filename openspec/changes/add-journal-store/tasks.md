# Tasks

Замороженные тесты (пишутся до запуска роя, кандидаты их не меняют):
- `internal/core/store/store_test.go` — пакет журнала: путь, права, версии схемы, запись и замена строки, чтение, сводка, порог, классы;
- `internal/core/run/journal_test.go` — запись строки из `fibe run` и `fibe select`, класс, сбой журнала, `journalEntry`;
- `internal/core/config/journal_min_n_test.go` — ключ `journal_min_n`;
- `cmd/fibe/journal_cmd_test.go` — `--class`, `journalNote`, `fibe report`.

В коммите тестов оркестратор добавляет `modernc.org/sqlite` в `go.mod`/`go.sum` (design, Context).

## 1. Пакет `internal/core/store`

- [ ] 1.1 `Classes`, `ErrUnknownClass`, `ValidateClass`, `DefaultPath`, `RepoKey`, `DefaultMinN`, `ResolveMinN`, `SchemaVersion`, `ErrSchemaTooNew`, типы `Entry`, `Cell`, `Journal`, `New`, `Path` (design §1).
- [ ] 1.2 `Upsert`: каталог `0700`, файл `0600`, права существующих не меняются; версия схемы читается первым запросом, более новая база не меняется побайтно; миграция версии 0 → 1; `ON CONFLICT(run_id)` сохраняет `started_at` и обновляет `updated_at`. Конкурентные записи из нескольких горутин не теряются.
- [ ] 1.3 `Entries`/`Stats`: файла нет — `(nil, nil)` без создания файла; чтение в режиме `ro`; фильтр по `repo`; группировка, порядок ячеек, `Statuses`, средние, `Reliable`.
- Проверка: `internal/core/store/store_test.go`.

## 2. Журнал в `run`

- [ ] 2.1 `RunSpec.Class`; проверка `store.ValidateClass` первой в `RunTask`; поля `RunReport.RunID`, `StartedAt`, `TaskClass`, `JournalError`; `newRunID` (design §2).
- [ ] 2.2 Интерфейс `Journal`, `(*Engine).WithJournal`, `journalEntry`, `recordJournal`; вызов в `RunTask` до `taskDone` при любом непустом отчёте; `SelectTask` → обёртка над `selectTask` с записью при непустом отчёте (design §3).
- Проверка: `internal/core/run/journal_test.go`.

## 3. Конфигурация и `cmd/fibe`

- [ ] 3.1 `config.Config.JournalMinN` (`journal_min_n`), слияние слоёв и проверка на отрицательное значение (design §5). Проверка: `internal/core/config/journal_min_n_test.go`.
- [ ] 3.2 `cmdRun`: флаг `--class`, ошибка использования до любых действий; `openJournal`; `WithJournal` в `cmdRun`/`cmdSelect`; `journalNote` в `stderr` (design §4).
- [ ] 3.3 `cmdReport(args, stdout, stderr)`, ветка `report` в `main`, строка справки; текстовая таблица и `--json` (design §4). Проверка: `cmd/fibe/journal_cmd_test.go`.

## 4. Документы и итоговая проверка

- [ ] 4.1 `DECISIONS.md`: запись D-021 (design §7) в формате соседних записей. Отметить выполненные пункты этого файла. Проверить `go build ./... && go vet ./... && go test -count=1 ./...` и `gofmt -l` (пусто).

## Workflow follow-up

- Приёмка ветки `fibe/add-journal-store`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- Живая проверка бинарником: `fibe run --class` на маленькой задаче пишет строку в `~/.local/share/fibe/journal.db`; `fibe report` её показывает; `FIBE_JOURNAL=/etc/passwd/x fibe run …` печатает предупреждение и не меняет код выхода.
- `openspec archive add-journal-store --yes`; в `HANDOFF.md` пункт приоритета 2 закрыт.
