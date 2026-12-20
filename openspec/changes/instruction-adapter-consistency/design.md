## Context

`buildPrompt(m turnModel)` в `internal/core/chat/request.go` собирает промпт и `InstructionSnapshot` одним проходом; `Service.model` хранит снимок в `turnModel.snapshot`, а `Service.Instructions` возвращает его. До изменения `claudeOnce` и native получали промпт через `systemPrompt`, `codexOnce` добавлял параграф про нативную песочницу снаружи, а все три считали отпечаток по-разному собранному тексту.

## Decisions

1. Параграф Codex — константа с текстом без разделителя. `buildPrompt` для `isCodex(m.profile)` дописывает `"\n\n" + параграф` в самом конце, после источника `repo_rules`, и добавляет источник `newSource("adapter", "codex", ruleOK, параграф, len(параграфа), "")`. `Bytes`/`FullSize`/`Hash` — только по параграфу. `developerInstructions` Codex остаётся байт-в-байт прежним, включая разделитель.
2. `snap.Fingerprint = fingerprint(prompt)` вычисляется в `buildPrompt` из полного возвращённого промпта, после всех дополнений. `Service.model` сохраняет промпт рядом со снимком (`m.prompt, m.snapshot = buildPrompt(m)`); `claudeOnce`, `codexOnce` и native (`ask`) используют этот промпт, а внешние адаптеры передают `r.model.snapshot.Fingerprint` в `claudePlan`. Так `ClaudeLink.Prompt` равен `snapshot.Fingerprint`.
3. Не трогать: все остальные условия `resume` в `claudePlan`, промпты сводок сжатия (`summaryPrompt`), `DropClaudeLink` при ручном сжатии, `gui/`.
4. `systemPrompt` — базовый промпт без адаптерного дополнения Codex, как до переноса. Причина: существующая внутренняя проверка `TestCodexGlobalExploreInstructions` (замороженный тест, менять нельзя) утверждает, что правила репозитория — конец базового промпта; полный промпт для отправки и снимка при этом собирается только `buildPrompt` (через `buildPromptParts(m, true)`), а `systemPrompt` вызывает тот же сбор с дополнением выключенным. Адаптеры `systemPrompt` не используют.

## Risks / Trade-offs

Повторный сбор промпта в `Instructions` и в ходе — отдельный вызов `Service.model`, но сбор детерминирован от прочитанных в нём же правил и настроек, поэтому отпечаток предсказуем при неизменённых входах. Любая смена `AGENTS.md` или `AppSettings.Instructions` между ходами меняет отпечаток и заставляет начать новую внешнюю сессию с пересказом истории.

## Проверка

Новые тесты `internal/core/chat/instruction_adapter_consistency_test.go` на поддельном Claude, поддельном Codex app-server и стенде: первый ход, неизменённый `resume`, смена `AGENTS.md` и `AppSettings.Instructions`, пересказ при перезапуске, текущие инструкции после ручного сжатия, обновление промпта native, равенство отпечатка сохранённой связи, байт-в-байт размещение параграфа и метаданные источника, приватность снимка.
