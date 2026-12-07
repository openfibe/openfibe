## Context

`cmdSelect` (`cmd/fibe/main.go`) вызывает `fs.Parse(args)` один раз и берёт `fs.Arg(0)` как идентификатор: флаги после него остаются в `fs.Args()` и не разбираются. Ошибки печатаются как `fmt.Fprintf(os.Stderr, "fibe select: %v\n", err)` и `"fibe run: %v\n"`, хотя `SelectTask` начинает свои ошибки с `fibe select <id>`, а `RunTask` в части путей — с `fibe run:`.

В `swarm.BestOfN` итог кандидата сообщается при `err == nil || ctx.Err() == nil`, то есть и при системной ошибке `runOne`. Тогда `res` — нулевой `CandidateResult`. В `run.Engine.RunTask` `em.candDone(rep)` и `em.candDone(esc)` вызываются до проверки ошибки `RunRepair`/`RunEscalate`.

## Goals / Non-Goals

**Goals:** три правки из proposal.

**Non-Goals:** разбор аргументов `fibe do`/`fibe plan`, тексты ошибок ядра, новые поля событий.

## Decisions

1. **`parseSelectArgs(fs *flag.FlagSet, args []string) (string, error)`** в `cmd/fibe/main.go`: `fs.Parse(args)`; если `fs.NArg() > 0`, первый позиционный аргумент — идентификатор, затем `fs.Parse(fs.Args()[1:])`. После второго разбора позиционных аргументов быть не должно, иначе ошибка `лишние аргументы: <…>`. Пустой `--id` считается незаданным. Если заданы непустой `--id` и позиционный аргумент, позиционный — лишний. Ошибка любого прохода `fs.Parse` — код `2`. `cmdSelect` возвращает `2` при ошибке разбора и печатает `fibe select: <ошибка>`.
2. **`printCmdError(w io.Writer, cmd string, err error)`**: печатает `err.Error()` как есть, если текст начинается с `cmd` (`fibe select`, `fibe run`), иначе `cmd + ": " + текст`. Используется в `cmdRun` и `cmdSelect` вместо `Fprintf(os.Stderr, "fibe …: %v\n", err)` там, где печатается ошибка из ядра.
3. **Итог кандидата.** В `swarm.BestOfN`: `if err == nil && opts.OnCandidateDone != nil`; комментарий у `BestOfNOptions.OnCandidateDone` — «вызывается после runOne без ошибки». В `run.go`: `em.candDone(rep)` переносится внутрь `if rErr == nil`, `em.candDone(esc)` — после проверки `eErr`.
4. **`RunReport.RepairError string \`json:"repair_error,omitempty"\``.** При `rErr != nil` (и не прерывании) — `report.RepairError = rErr.Error()`, прогон продолжается как прежде. `printRunSummary` печатает `  repair(1): ошибка: <текст>`, если поле непусто.

## Risks / Trade-offs

- [Сценарий «События итога кандидата несут результат гейта» больше не встречает итог упавшего кандидата] → сценарий говорит о завершившемся кандидате; системная ошибка — не итог гейта.
