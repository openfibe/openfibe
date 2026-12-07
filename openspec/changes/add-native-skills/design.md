## Context

- **Скиллы** (`internal/core/skills`, D-023):
  - `Discover(roots, allowShell) (*Catalog, error)` даёт `Catalog.Skills []Skill` с полями `Name`, `Description`, `Body`, `ShellAllowed`, `Dir` и др.
  - `Prepare(ctx, Request)` выбирает скиллы (явные и по триггерам), рендерит вставки и возвращает `Result{Applied, Warnings, Block}`.
  - `replaceShell(body, fn)` применяет `fn` к вставкам `` !`…` `` (`shellRe`) вне огороженных блоков.
  - Заглушка — `ShellStub`, лимит — `MaxInjectBytes` (32 КиБ).
- **Ядро:** `run/skills.go` `prepareSkills` вызывает `discoverSkills` и `Prepare` и пишет `spec.TaskPrompt += res.Block` и `spec.appliedSkills`. Сам каталог после подготовки не сохраняется.
- **Рой:** `swarm.BestOfNOptions` передаёт кандидату `executor.ExecRequest{WorkDir, Prompt, SystemAppend, Profile, Mode: ModeImplement, Timeout}` (`swarm.go`). `CandidateResult` копирует поля `ExecResult`.
- **Нативный цикл** (`internal/core/native`, D-030):
  - системный промпт — константа плюс строка о схеме плюс `SystemAppend`;
  - инструменты — `set.Specs()` (без `attempt_completion` при схеме) плюс `structured_output`;
  - блоки `tool_use` разбираются по имени.

## Goals / Non-Goals

**Goals:** каталог скиллов и `invoke_skill` в нативном цикле; каталог для кандидатов роя; учёт загруженных скиллов в отчёте. Всё проверяется на `httptest` и стабах `Executor`.

**Non-Goals:**
- конденсация контекста — следующий change;
- каталог для судьи, зондов, `test_author`, критика и планировщика;
- исполнение shell-вставок при `invoke_skill`;
- каталог в промпте `CLIExecutor`;
- колонка скиллов в журнале (схема v2, D-023 follow-up);
- выбор скиллов по `paths`.

## Decisions

1. **`executor`:**
   ```go
   type SkillRef struct {
       Name        string `json:"name"`
       Description string `json:"description,omitempty"`
       Body        string `json:"-"`
   }
   // ExecRequest
   Skills []SkillRef
   // ExecResult
   SkillsInvoked []string `json:"skills_invoked,omitempty"`
   ```
2. **`skills.StubBody(s Skill) string`** — `replaceShell(s.Body, func(string) string { return ShellStub })`. `ShellAllowed` не учитывается.
3. **Ядро:**
   - `prepareSkills` сохраняет каталог в `spec` (неэкспортируемое поле `skillCatalog []executor.SkillRef`). Элементы — `Catalog.Skills` без имён из `res.Applied`, по возрастанию имени: `{Name, Description, Body: skills.StubBody(s)}`.
   - Без корней поиска каталог `nil`.
   - `swarm.BestOfNOptions.Skills []executor.SkillRef` уходит в `ExecRequest.Skills` в `runOne` — общем пути кандидатов, repair (`RepairOptions.Base`) и эскалации (`EscalateOptions.Base`). Эскалация идёт на платном `CLIExecutor`, который каталог не использует.
   - Скилл, пропущенный `Prepare` по лимиту блока, в `Applied` не попадает и потому входит в каталог: тело агент загрузит сам.
   - `fibe do` идёт через тот же `prepareSkills`.
   - `swarm.CandidateResult.SkillsInvoked []string` (`json:"skills_invoked,omitempty"`) копируется из `ExecResult`.
4. **`NativeExecutor`, системный промпт.** При `len(req.Skills) > 0` после строки о схеме и до `SystemAppend` дописывается:
   ```
   \n\n## Скиллы\nСкиллы проекта — инструкции для типовых задач. Если задача подходит под скилл, загрузи его вызовом invoke_skill.\n- <name>: <описание ≤1536 символов>\n…
   ```
   - Описание обрезается по рунам (`[]rune`) до 1536.
   - Переводы строк в описании заменяются пробелами.
   - Пустое описание — строка `- <name>`.
5. **`NativeExecutor`, инструмент.** Спецификация инструмента:
   ```go
   tools.Spec{Name: "invoke_skill",
       Description: "Загрузить инструкции скилла по имени из раздела «Скиллы» системного промпта.",
       InputSchema: {"type":"object","properties":{"name":{"type":"string","description":"имя скилла"}},"required":["name"]}}
   ```
   Добавляется в конец списка при непустом каталоге, в любом режиме и при схеме. Перехват — до `set.Exec`:
   - вход не разбирается — ошибка инструмента `некорректный вход invoke_skill: …`;
   - имя не найдено — ошибка `неизвестный скилл <имя>; доступны: a, b`;
   - пустое тело — пустой результат без ошибки, имя идёт в `SkillsInvoked`;
   - иначе результат — тело, обрезанное до `skills.MaxInjectBytes` байт (строка обрезки в лимит не входит; предел набора `native/tools` к результату не применяется — результат формируется до `set.Exec`) с откатом к началу руны и строкой `\n[скилл обрезан: <показано> байт из <всего>]`. Имя добавляется в `SkillsInvoked`, если его там ещё нет.
6. **Отчёт:** `report.json` сериализует `CandidateResult` — поле `skills_invoked` появляется само.

## Risks / Trade-offs

- **Рост системного промпта при большом числе скиллов.** 1536 символов на скилл; у владельца около 10 скиллов — до 15 КиБ, при `n_ctx` 1М это приемлемо. Порог числа скиллов — follow-up.
- **Модель может не звать `invoke_skill`.** Тогда поведение как сейчас (только внедрённые скиллы). Эффект измерит `fibe bench`.
