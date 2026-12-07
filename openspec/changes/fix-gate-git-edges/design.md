## Context

`isBuildFailure(output)` (`selector.go`) — `strings.Contains(output, "build failed") || strings.Contains(output, "[setup failed]")`. Замороженный тест `fibe_probe_05_test.go` требует `true` для `FAIL\texample.com/demo [setup failed]` и для `FAIL example.com/demo [build failed]` (пробел вместо таба) и `false` для обычного провала.

Команда ячейки зонда собирается конкатенацией: `"go test -count=1 " + pkgArg` или с `-run '<pattern>'`; `pkgArg` — `.` или `./<каталог файла зонда>`. Её исполняет `gate.Run` через `sh -c`.

`ChangesSince` (`gitx.go`) разбирает `git diff --cached --name-status --no-renames -z <base>` и раскладывает записи по `A`, `M`/`T`, `D`. Остальные буквы пропускаются.

## Goals / Non-Goals

**Goals:** три правки из proposal.

**Non-Goals:** запуск `go test` без шелла; изменение фильтра `-run`; поддержка переименований.

## Decisions

1. **`buildFailureRe = regexp.MustCompile("(?m)^FAIL[ \\t]+.+ \\[(build|setup) failed\\]\\s*$")`**; `isBuildFailure` — `buildFailureRe.MatchString(output)`. Путь пакета — `.+`, а не `\\S+`: каталог с пробелом go считает недопустимым путём импорта и печатает `FAIL\texample.com/demo/odd dir [setup failed]`; с `\\S+` такой зонд получал бы `fail` и уходил судье, а не в `skipped_files` (ревью `d034574`).
2. **`shellQuote(s string) string`** в `selector.go`: `"'" + strings.ReplaceAll(s, "'", `'\''`) + "'"`. Сборка команды ячейки выносится в **`probeCellCmd(rel string, content []byte) string`**: пакет — `.` для зонда в корне, иначе `shellQuote("./" + каталог)`; с фильтром — `go test -count=1 -run '<pattern>' <пакет>`, без — `go test -count=1 <пакет>`. Цикл ячеек вызывает её один раз на файл.
3. **`parseNameStatus(out []byte) (WorkspaceChanges, error)`** в `gitx.go`: выделенный из `ChangesSince` разбор вывода `-z` (вместе с сортировкой), чтобы неизвестный статус проверялся юнит-тестом без подделки git. Пустой статус, за которым есть ещё непустые поля, — ошибка `некорректный вывод git diff --name-status -z` (пустое поле в конце вывода — норма); пустой путь после статуса (обрезанный вывод) — та же ошибка. Ветка `default` в `switch status[0]` — `return WorkspaceChanges{}, fmt.Errorf("неизвестный статус %q изменения %s в git diff --name-status", status, path)`. `ChangesSince` вызывает её на `diffRes.Stdout`.

## Risks / Trade-offs

- [Будущие версии `go test` изменят формат итоговой строки] → провал сборки станет `fail`, а не `compile_error`. Это лучше обратного: файл зонда не будет отброшен как «не собирается у всех» по ошибке.
