## ADDED Requirements

### Requirement: Агентный цикл поверх Messages API
`NativeExecutor` SHALL вести диалог через `POST <base_url>/v1/messages` профиля с моделью `Profile.Model`, системным промптом исполнителя плюс `SystemAppend`, первым сообщением `Prompt` и инструментами `native/tools` (режим запроса, корень `WorkDir`). Блоки `tool_use` SHALL исполняться по порядку, их результаты — уходить следующим сообщением, а ответ ассистента — возвращаться модели без изменений, включая `thinking`.

#### Scenario: Запись файла и завершение
- **WHEN** модель отвечает вызовом `write_file` (`a.txt`), затем вызовом `attempt_completion` с итогом `готово`
- **THEN** файл `a.txt` MUST появиться в `WorkDir`, второй запрос MUST содержать ответ ассистента первого хода целиком и `tool_result` с `tool_use_id` вызова `write_file`, итог MUST иметь `ResultText` `готово`, `ExitCode` 0, `IsError` false и `Turns` 2

#### Scenario: Ошибка инструмента не обрывает цикл
- **WHEN** модель вызывает `edit_file` для несуществующего файла, затем отвечает текстом `ок` без `tool_use`
- **THEN** сервер MUST получить 2 запроса, второй MUST содержать `tool_result` с `is_error: true`, а итог MUST иметь `IsError` false и `ResultText` `ок`

#### Scenario: Режим только чтения
- **WHEN** запрос имеет режим `readonly`
- **THEN** список инструментов запроса к модели MUST NOT содержать `write_file` и `edit_file`

#### Scenario: Системный промпт и заголовки
- **WHEN** запрос имеет `SystemAppend` «ракурс surgical», а `base_url` профиля оканчивается на `/`
- **THEN** запрос MUST уйти на путь `/v1/messages` (без двойного `/`), с заголовком `anthropic-version`, моделью профиля, а поле `system` MUST содержать «ракурс surgical»

### Requirement: Завершение цикла и учёт
Блоки `tool_use` SHALL исполняться при любом `stop_reason`. Цикл SHALL завершаться вызовом `attempt_completion` (итог — его `result`) или ответом без блоков `tool_use` с `stop_reason`, отличным от `max_tokens` (итог — текст ответа). `Turns` SHALL равняться числу ответов модели; `InputTokens` — сумме `input_tokens`, `cache_read_input_tokens` и `cache_creation_input_tokens` всех ответов; `OutputTokens` — сумме `output_tokens`. `RawOutput` SHALL содержать транскрипт диалога в JSON.

#### Scenario: Ответ без инструментов
- **WHEN** модель сразу отвечает текстом `ничего не нужно` без `tool_use` (`stop_reason: end_turn`)
- **THEN** итог MUST иметь `ResultText` `ничего не нужно`, `ExitCode` 0 и `Turns` 1

#### Scenario: Сумма токенов
- **WHEN** два ответа модели несут `usage` `{input_tokens: 10, cache_read_input_tokens: 5, output_tokens: 3}` и `{input_tokens: 2, cache_read_input_tokens: 20, output_tokens: 4}`
- **THEN** итог MUST иметь `InputTokens` 37 и `OutputTokens` 7

#### Scenario: Транскрипт
- **WHEN** цикл завершён ответом модели или сбоем (`400`)
- **THEN** в обоих случаях `RawOutput` MUST быть корректным JSON, содержащим текст `Prompt`

### Requirement: Права файла транскрипта
Файл транскрипта кандидата в каталоге прогона (`cN.raw.json`) SHALL быть доступен только владельцу (`0600`): транскрипт содержит вывод инструментов, в том числе `terminal`.

#### Scenario: Права файла транскрипта
- **WHEN** сохраняются артефакты прогона с кандидатом, у которого непустой `RawOutput`, в том числе поверх файла `c1.raw.json` с правами `0644` от прошлого прогона
- **THEN** `c1.raw.json` MUST иметь права `0600`

### Requirement: Структурированный ответ
При непустом `ExecRequest.JSONSchema` список инструментов SHALL содержать `structured_output` со входной схемой `JSONSchema` и SHALL NOT содержать `attempt_completion`. Вызов `structured_output` со всеми полями из `required` схемы SHALL завершать цикл с `StructuredOutput`, равным входу вызова. Вызов без обязательного поля SHALL быть ошибкой инструмента с перечнем недостающих полей.

#### Scenario: Успешный структурированный ответ
- **WHEN** `JSONSchema` требует поле `verdict`, а модель вызывает `structured_output` с `{"verdict":"winner"}`
- **THEN** итог MUST иметь `StructuredOutput`, равный `{"verdict":"winner"}`, и `IsError` false, а список инструментов запроса MUST содержать `structured_output` и MUST NOT содержать `attempt_completion`

#### Scenario: Недостающее поле
- **WHEN** модель вызывает `structured_output` с `{}` при обязательном `verdict`
- **THEN** следующий запрос MUST содержать `tool_result` с `is_error: true` и словом `verdict`

### Requirement: Напоминание о структурированном ответе
При непустом `JSONSchema` ответ модели без `tool_use` (кроме `stop_reason: max_tokens`) SHALL получать одно напоминание вызвать `structured_output`; повторный такой ответ SHALL завершать цикл с `IsError`.

#### Scenario: Ответ текстом вместо вызова
- **WHEN** при `JSONSchema` модель дважды подряд отвечает текстом без `tool_use`
- **THEN** второй запрос MUST содержать напоминание со словом `structured_output`, а итог MUST иметь `IsError` true и пустой `StructuredOutput`

### Requirement: Сбой модели — результат, а не ошибка
Ошибка сети, ответ `5xx` или `429` SHALL повторяться не более 3 раз; прочие `4xx` SHALL NOT повторяться. Исчерпанные повторы, `4xx`, ответ с `stop_reason: max_tokens` без `tool_use` и превышение лимита ходов SHALL возвращать итог с `IsError` true, `ExitCode` 1, текстом причины в `ResultText` и нулевой ошибкой `Run`.

#### Scenario: Повтор после 500
- **WHEN** первый запрос получает `500`, второй — нормальный ответ без `tool_use`
- **THEN** итог MUST иметь `IsError` false, сервер MUST получить 2 запроса

#### Scenario: Повторы исчерпаны
- **WHEN** все запросы получают `503`
- **THEN** сервер MUST получить 4 запроса, итог MUST иметь `IsError` true и `ExitCode` 1

#### Scenario: Повтор после 429
- **WHEN** первый запрос получает `429`, второй — нормальный ответ без `tool_use`
- **THEN** итог MUST иметь `IsError` false, сервер MUST получить 2 запроса

#### Scenario: 400 без повтора
- **WHEN** запрос получает `400`
- **THEN** сервер MUST получить ровно 1 запрос, итог MUST иметь `IsError` true и `ExitCode` 1, ошибка `Run` MUST быть nil

#### Scenario: Лимит ходов
- **WHEN** лимит ходов 3, а модель каждый раз вызывает `terminal` с `ls`
- **THEN** сервер MUST получить 3 запроса, итог MUST иметь `IsError` true и `Turns` 3

#### Scenario: Обрезка по max_tokens
- **WHEN** ответ без `tool_use` имеет `stop_reason: max_tokens`
- **THEN** итог MUST иметь `IsError` true и `ExitCode` 1

### Requirement: Срок и отмена
Срок запуска SHALL браться из `ExecRequest.Timeout`, а при нуле — из `Profile.TimeoutMin`. Истёкший срок SHALL давать итог с `TimedOut` true и нулевой ошибкой; отмена контекста вызывающим SHALL давать ошибку, распознаваемую как `context.Canceled`, без `TimedOut`. Ни срок, ни отмена SHALL NOT повторять запрос. Итог, полученный до истечения срока (вызов `attempt_completion` или ответ без `tool_use`), SHALL возвращаться как есть, без `TimedOut`.

#### Scenario: Срок истёк во время запроса
- **WHEN** сервер не отвечает, а `Timeout` 200 мс
- **THEN** `Run` MUST вернуться не позже чем через 5 с с `TimedOut` true и нулевой ошибкой

#### Scenario: Срок истёк во время инструмента
- **WHEN** модель вызывает `terminal` с `tail -f a.txt` (файл есть), а `Timeout` 300 мс
- **THEN** `Run` MUST вернуться не позже чем через 5 с с `TimedOut` true и нулевой ошибкой, а сервер MUST получить ровно 1 запрос

#### Scenario: Отмена вызывающим
- **WHEN** контекст вызова отменён, пока сервер не отвечает
- **THEN** `Run` MUST вернуть ошибку, для которой `errors.Is(err, context.Canceled)`, и итог без `TimedOut`

### Requirement: Неподдерживаемый профиль
`NativeExecutor` SHALL отклонять ошибкой `Run`, без запросов к модели, профиль с `kind`, отличным от `local_stand`, а также профиль с пустым `base_url` или `model`.

#### Scenario: Подписочный профиль
- **WHEN** `Run` получает профиль `kind: claude_sub`
- **THEN** `Run` MUST вернуть ошибку, и сервер MUST NOT получить ни одного запроса

### Requirement: Выбор исполнителя по профилю
Ядро по умолчанию SHALL передавать запрос `NativeExecutor`, если `Profile.Executor` равен `native`, и `CLIExecutor` — если поле пусто или равно `cli`. Неподключённый (nil) выбранный исполнитель SHALL давать ошибку, а не панику.

#### Scenario: Маршрутизация
- **WHEN** `Dispatch` получает запрос с `Profile.Executor: native`, затем запрос с пустым `Profile.Executor`
- **THEN** первый MUST уйти в исполнитель `Native`, второй — в `CLI`

#### Scenario: Исполнитель не подключён
- **WHEN** `Dispatch` без `Native` получает запрос с `Profile.Executor: native`
- **THEN** `Run` MUST вернуть ошибку
