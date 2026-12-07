## Context

`executor.Executor` — граница ядра с агентным циклом. Сейчас её реализует только `CLIExecutor` (`claude -p`). `run.NewEngine(nil, …)` подставляет его по умолчанию, `cmd/fibe` всегда зовёт `NewEngine(nil, nil)`.

Модель локального стенда записывается в `Profile.Model` на preflight (`run.go`, `localProf.Model = probeRes.ModelID`).

Инструменты — пакет `internal/core/native/tools` (change `add-native-tools`):
- `tools.New(Options{Root, Mode, TerminalTimeout, MaxOutput, Allow})`;
- `Set.Specs() []Spec` (`name`/`description`/`input_schema`);
- `Set.Exec(ctx, name, input) Result{Content, IsError, Done}`.

Схему со стороны ядра шлют двое: планировщик (`planner.JSONSchema`) и судья (`selector.JudgeJSONSchema`); оба сами разбирают и проверяют ответ.

Сбой исполнителя кандидата (ошибка `Run`) прерывает рой (`swarm.go`: `исполнение кандидата …: %w`). `CLIExecutor` поэтому возвращает ненулевой код `claude -p` результатом, а ошибкой — только отмену и неудачный запуск.

## Goals / Non-Goals

**Goals:** цикл из proposal; полностью проверяемый на `httptest.Server` без стенда; выбор исполнителя полем профиля.

**Non-Goals:**
- клиент OpenAI `/v1/chat/completions`;
- `kind: api`/`claude_sub` для `native`;
- `invoke_skill` и конденсация контекста (следующий change);
- `fibe bench` и флаг `--executor`;
- потоковые ответы (`stream`);
- полная проверка JSON Schema;
- параметры сэмплирования (температура — умолчание сервера);
- ограничение путей записи `test_only` (`probe_author`/`test_author` пишут только `*_test.go`): `tools` дают `test_only` тот же набор, что `implement`, как и `CLIExecutor` (`acceptEdits`); отложено в follow-up (`fix-probe-collection`, design).

## Decisions

1. **API пакета `internal/core/native`:**
   ```go
   type Options struct {
       HTTPClient      *http.Client    // nil — &http.Client{} (срок задаёт контекст)
       MaxTurns        int             // 0 — 200 ответов модели
       MaxTokens       int             // 0 — 16384
       RetryDelays     []time.Duration // nil — {2s, 4s, 8s}; число повторов = len
       TerminalTimeout time.Duration   // передаётся в tools.Options
   }
   type Executor struct{ /* opts */ }
   func New(opts Options) *Executor
   func (e *Executor) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
   ```
2. **Проверка запроса до сети** (ошибка `Run`):
   - `Profile.Kind != local_stand` — `исполнитель native не поддерживает kind <kind>`;
   - пустой `BaseURL` или `Model` — ошибка;
   - `JSONSchema` не разбирается как JSON-объект — ошибка;
   - ошибка `tools.New(Options{Root: WorkDir, Mode: req.Mode, TerminalTimeout})` — ошибка.
3. **Запрос** — `POST strings.TrimRight(BaseURL, "/") + "/v1/messages"`:
   - заголовки: `content-type: application/json`, `anthropic-version: 2023-06-01`, `x-api-key: local`;
   - тело: `{"model", "max_tokens", "system", "messages", "tools"}`.

   `system` — константа `systemPrompt` (по-русски):
   - рабочая копия — корень путей;
   - пользоваться инструментами;
   - не коммитить и не переключать ветки;
   - завершить вызовом `attempt_completion` с кратким итогом, а при схеме — `structured_output`.

   Затем `"\n\n" + SystemAppend`, если он не пуст. `tools` — `Set.Specs()`; при схеме `attempt_completion` убирается и добавляется `{"name":"structured_output","description":…,"input_schema":<JSONSchema>}`.
4. **Сообщения:**
   - первое — `{"role":"user","content":<Prompt>}`;
   - ответ модели — `{"role":"assistant","content":<content ответа, json.RawMessage без изменений>}`;
   - результаты — `{"role":"user","content":[{"type":"tool_result","tool_use_id","content","is_error"}…]}`;
   - напоминание — `{"role":"user","content":"Ответь вызовом инструмента structured_output."}`.
5. **Ход цикла.** Перед запросом проверяется лимит:
   ```
   turns == MaxTurns → IsError «исчерпан лимит ходов (<N>)»
   ```
   Затем:
   - ответ разбирается в `content []json.RawMessage`, `stop_reason`, `usage`;
   - `Turns++`, токены суммируются;
   - блоки `tool_use` (`id`, `name`, `input`) исполняются по порядку при любом `stop_reason`, в том числе `max_tokens` (оборванный вход даст ошибку инструмента `некорректный вход`, модель повторит);
   - есть блоки `tool_use` → результаты одним сообщением и следующий ход.

   Исполнение блока:
   - `structured_output` при схеме — проверка `required`, успех завершает цикл;
   - `structured_output` без схемы — передаётся в `Set.Exec` (неизвестный инструмент — ошибка от него);
   - `attempt_completion` при схеме — ошибка `используй structured_output`;
   - прочие — `Set.Exec(runCtx, …)`;
   - `Done` — итог `Content`, остальные блоки не исполняются, запросов больше нет.

   Нет блоков `tool_use`:
   - `stop_reason == max_tokens` → IsError `ответ модели обрезан по max_tokens`;
   - при схеме без ответа — первое такое — напоминание, второе — IsError `модель не вернула structured_output`;
   - иначе итог — тексты блоков `text` через `\n`.
6. **`structured_output`:** вход разбирается в `map[string]json.RawMessage`:
   - не объект — ошибка инструмента;
   - недостающие поля из `required` схемы, в порядке схемы — ошибка `нет обязательных полей: a, b`;
   - иначе `StructuredOutput = input` и конец.
7. **Сбои HTTP:**
   - ошибка транспорта при живом `runCtx`, `5xx` и `429` — повтор после `RetryDelays[i]` (ожидание прерывается контекстом);
   - иные коды кроме 200 — без повтора;
   - итог сбоя — IsError с `модель ответила <код>: <первые 500 байт тела>` или `запрос к модели: <ошибка>`;
   - тело ответа читается через `io.LimitReader` (64 МиБ);
   - 200 с неразбираемым JSON — IsError без повтора.
8. **Итог:**
   - `ExitCode` 0, при `IsError` — 1;
   - `Duration` — от начала `Run`;
   - `RawOutput` — `json.Marshal` транскрипта `{model, system, messages, result_text, is_error}` (в том числе при сбое и сроке).
   - *(ревью 8b38489, e1e055e)* `run.saveArtifacts` удаляет старый `cN.raw.json` и пишет новый с правами `0600`: транскрипт содержит вывод `terminal`, а `cat .env` фильтр секретов не перехватывает.
9. **Срок и отмена.** `runCtx` с дедлайном (`Timeout`, иначе `TimeoutMin`); дедлайн дочернего контекста родительский `ctx` не отменяет. Контексты проверяются после неудачного запроса и после исполнения инструментов, перед следующим запросом:
   - `ctx.Err() != nil` (вызывающий) → `res, fmt.Errorf("выполнение агента native прервано: %w", ctx.Err())`;
   - иначе `runCtx.Err() != nil` → `TimedOut = true`, `ExitCode = -1`, ошибка nil.

   Готовый итог (`Done`, ответ без `tool_use`, `structured_output`) возвращается как есть, даже если срок истёк в тот же момент. Это соответствует требованию `swarm-execution` «Результат завершившегося процесса не теряется». Срок и отмена не считаются сбоем HTTP и не повторяются; пауза повтора прерывается контекстом.
10. **`executor.Dispatch`:**
    ```go
    type Dispatch struct{ CLI, Native Executor }
    func (d Dispatch) Run(ctx context.Context, req ExecRequest) (ExecResult, error)
    ```
    - `req.Profile.Executor == config.ExecutorNative` → `Native` (nil — ошибка `исполнитель native не подключён`);
    - иначе `CLI` (nil — ошибка `исполнитель cli не подключён`).
11. **`config`:**
    - `Profile.Executor string` (`yaml:"executor,omitempty" json:"executor,omitempty"`);
    - константы `ExecutorCLI = "cli"`, `ExecutorNative = "native"`.

    `readLayer` проверяет каждый профиль слоя:
    - значение вне {"", cli, native} — `профиль <имя>: неизвестный executor <значение>`;
    - `native` при `kind != local_stand` — `профиль <имя>: executor native поддерживает только kind local_stand`.
12. **Сборка:** `run.NewEngine(nil, …)` подставляет `executor.Dispatch{CLI: executor.NewCLIExecutor(""), Native: native.New(native.Options{})}`.

## Risks / Trade-offs

- **Рост контекста без конденсации.** У стенда `n_ctx` 1М, лимит ходов 200 и обрезка вывода инструментов (30000 байт) держат диалог в пределах. Конденсация — следующий change.
- **Локальная модель зовёт инструменты текстом, а не `tool_use`.** Тогда цикл завершится итогом-текстом, а гейт кандидата будет красным: рой это переживает. Паритет с `CLIExecutor` измерит `fibe bench`.
- **`thinking` с пустой подписью.** Настоящий Anthropic API отклонит такой блок, но он и не выдаёт пустых подписей; стенд принимает свои же блоки (проверено).
