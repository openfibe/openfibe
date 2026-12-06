# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/gate/base_green_test.go`, `internal/core/gitx/commit_files_test.go`, `internal/core/testauthor/testauthor_test.go`, `internal/core/run/test_author_test.go`, `cmd/fibe/test_author_note_test.go`.

## 1. Сентинел зелёной базы (`gate`)

- [x] 1.1 `gate.ErrBaseGreen`; `Preflight` в `red_green` при зелёном гейте возвращает `fmt.Errorf("%w: нужен падающий тест или --gate-mode regression", ErrBaseGreen)` (design §1); проверить замороженным `internal/core/gate/base_green_test.go`: `errors.Is` для гейта `true`, текст содержит `--gate-mode regression`; `exit 1` в `red_green` — без ошибки; `regression` с `exit 1` — ошибка не `ErrBaseGreen`.

## 2. Коммит набора файлов (`gitx`)

- [x] 2.1 `CommitFilesOptions` и `Repo.CommitFiles` (design §3); проверить замороженным `internal/core/gitx/commit_files_test.go`: родитель коммита — `Parent`, изменены ровно пути `Files` (включая вложенный каталог), `patch` их содержит; HEAD, текущая ветка и `git status --porcelain` репозитория пользователя не изменились; путь с `..` и абсолютный — ошибка; пустой `Files` — ошибка; временная рабочая копия удалена.

## 3. Попытка `test_author` (`testauthor`)

- [x] 3.1 Пакет `internal/core/testauthor`: `AgentExecutor`, `Options`, `Attempt`, `Run` (design §2) — рабочая копия, промпт с `(test_author)`, вызов агента в `ModeTestOnly`, отказ агента, сбор `Files`/`IgnoredFiles` по `ChangesSince`; проверить замороженным `internal/core/testauthor/testauthor_test.go`: промпт и параметры запроса, `IsError`/`TimedOut`/ошибка `exec.Run` — отказ, отмена во время агента — ошибка с `context.Canceled`, отброшенные правки `calc.go` и существующего теста — в `IgnoredFiles`, новый `testdata/` — в `Files`.
- [x] 3.2 Приёмка: нет `*_test.go` — отказ; синтаксическая ошибка — отказ с путём, гейт не запускается; `CommitFiles` и гейт на чистой рабочей копии `CommitSHA`: RED — принят (в том числе ошибка сборки из-за отсутствующего символа), зелёный — отказ, истёкший срок — отказ со сроком, отмена во время гейта — ошибка; рабочие копии удалены; проверить тем же файлом.

## 4. Шаг в `fibe run` (`run`)

- [x] 4.1 `StageTestAuthor`, `TestAuthorReport`, `RunReport.TestAuthor`; ветка `ErrBaseGreen` без `--frozen-tests` → шаг после создания отчёта и первой записи `task.md`; попытки по ползунку с проверкой `PaidCalls < MaxPaidCalls`, учёт платной попытки и токенов локальной, прерывание → `INTERRUPTED`, системная ошибка → `saveJoin` (design §4); проверить замороженным `internal/core/run/test_author_test.go`: полосы `--cheap`/`--balanced`/`--quality`, бюджет `MaxPaidCalls: 1`, события `test_author`, прерывание во время платной попытки и во время её гейта, шаг не запускается при красной базе, при `--frozen-tests` и в `regression`.
- [x] 4.2 Принятая попытка: новый `frozenSHA` в отчёте, дополненный текст задачи для роя, зондов, судьи и в `task.md`, манифест заново на новом `frozenSHA`; ни одной принятой — `NEEDS_HUMAN` без ошибки, рой не запускается; `test_author<N>.patch`/`.gate.log` в `saveArtifacts` через `writeOrRemove` с отброшенной ошибкой; проверить тем же файлом: `DQ_TEST_TAMPERED` у кандидата, удалившего тест `test_author`, тест в первом коммите ветки победителя, артефакты попыток, рабочее дерево пользователя не изменилось.

## 5. Сводка `fibe run` (`cmd/fibe`)

- [x] 5.1 `testAuthorNotes(rep)` и вызов в `printRunSummary` (design §5); проверить замороженным `cmd/fibe/test_author_note_test.go`.

## 6. Документы и итоговая проверка

- [x] 6.1 `DECISIONS.md`: запись `D-019` (шаг `test_author` в `fibe run`: условие запуска, полосы, приёмка только новых тестовых файлов, `NEEDS_HUMAN` при провале, решения 1–4 из `proposal.md`); `2026-12-03-openfibe-design.md` §5.9 «Двойной вход…», п. 1 — абзац о том, что `fibe run` без `--frozen-tests` при зелёной базе выполняет `test_author` сам; проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## 7. Круг правок fix1 (ревью `19aa23b`)

Замороженные тесты fix1: `internal/core/testauthor/fix1_regular_files_test.go`, `internal/core/run/test_author_fix1_test.go`.

- [x] 7.1 `testauthor.Run`: путь из `Added`, который по `os.Lstat` не обычный файл, — в `IgnoredFiles` при любом имени, содержимое не читается (design §2 п. 4); проверить замороженным `internal/core/testauthor/fix1_regular_files_test.go`: ссылка `x_test.go` на файл-секрет вне репозитория — в `IgnoredFiles`, не в `Files`, при отсутствии других тестов — отказ «новых тестов нет»; ссылка рядом с настоящим тестом — попытка принята, секрета нет ни в `CommitSHA`, ни в `Patch`; ссылка на каталог в `testdata/` и вложенный git-репозиторий в `testdata/` — в `IgnoredFiles`, без ошибки.
- [x] 7.2 `testauthor.Run`: при отказе на гейте `Patch` сохраняется (design §2 п. 7); проверить тем же файлом: тест, который не падает, — отказ, `CommitSHA` пуст, `Patch` содержит файл теста.
- [x] 7.3 Учёт платной попытки при системном сбое шага (design §4) — доказательство тестом: замороженный `internal/core/run/test_author_fix1_test.go`: локальная попытка пуста, рабочая копия платной попытки не создаётся → `NEEDS_HUMAN`, ошибка называет `test_author`, `paid_calls == 1`, в `report.json` тоже `1`; кандидаты не запускаются.
- [x] 7.4 `DECISIONS.md`: в D-019 добавить follow-up по ревью `19aa23b` (fix1: обычные файлы, `Patch` отклонённой на гейте попытки, тест учёта платной попытки; оставшиеся Minor 4–7 из отчёта ревью — follow-up). Проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/add-test-author`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- Живая проверка бинарником с ветки до слияния: пробный репозиторий с зелёной базой без `--frozen-tests`, `--cheap` (бесплатная полоса) — шаг `test_author` на стенде, `frozen_sha` с тестом, рой стартует.
- Живая проверка D-018 (длительность шага `probes`), если в прогоне будут зонды в пакете `run`.
- `openspec archive add-test-author --yes`; в `HANDOFF.md` блок `add-test-author` приоритета 2 закрыт.
