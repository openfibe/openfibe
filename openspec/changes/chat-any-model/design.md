## Context

Диалог ведёт модель двумя путями (`internal/core/chat/turn.go`):
- профиль Claude — свой цикл через программу `claude`;
- профиль `local_stand` — потоковый клиент `native.StreamClient`, который шлёт Anthropic Messages на `<base_url>/v1/messages` с заголовком `x-api-key: local`.

Остальные виды `Service.Models` пропускает, `Service.model` отклоняет. Вид `api` объявлен в `config`, но нигде не разбирается: проверка полосы считает его профилем, запускающим `claude`. Профиль из слоя репозитория целиком заменяет профиль общего конфига с тем же именем (`mergeConfig`).

## Goals / Non-Goals

**Goals:**
- любой сервис с API Anthropic или OpenAI ведёт диалог тем же циклом, что и стенд;
- хранимая история диалога остаётся в блоках Anthropic при любом формате;
- ключ не лежит в YAML и уходит только на адрес, для которого сохранён.

**Non-Goals:**
- профиль `api` ролью роя (кандидат, планировщик, судья);
- Responses API OpenAI, Gemini native API, картинки;
- кэш подсказок `cache_control`, цена ходов в деньгах.

## Decisions

### 1. Конфиг
- `Profile.Format string` (`yaml:"format,omitempty"`). Константы `FormatAnthropic`, `FormatOpenAI`.
- `readLayer` проверяет профиль `api`:
  - обязательные `base_url` и `model`;
  - `format` пуст или из двух значений; `format` у другого вида — ошибка;
  - `executor` у `api` — ошибка;
  - полоса по умолчанию `paid`, `free` допустима. `runsClaude` для `api` — `false`.
- Профиль слоя репозитория заменяет профиль общего конфига с тем же именем целиком (`mergeConfig`). Поэтому слой репозитория не может поменять `base_url` или `model` профиля `api`, не став другим видом, а ключ уходит только профилю `api`.
- `checkRepoLayer` отказывает профилю `kind: api` с текстом «profile X: kind api can be set only in the shared config (~/.config/fibe/profiles.yaml)».
- После слияния проверяется, что `default_local`, `default_paid` и `modes.<режим>.local`/`paid` не называют профиль `api`: «load config: <ключ> names profile X of kind api, it can only lead a chat». `Mode` с незаданными ролями берёт `default_*`, а без них — первый по имени профиль полосы (`firstInLane`); он пропускает профили `api`, иначе неявной ролью роя стал бы профиль `api`.
- `config.APIServices()` — готовые сервисы, типизированный список `[]APIService{ID, Name, BaseURL, Format, Family}`:

  | ID | Name | BaseURL | Format | Family |
  |---|---|---|---|---|
  | `anthropic` | Anthropic | `https://api.anthropic.com` | anthropic | claude |
  | `zai` | Z.ai (GLM) | `https://api.z.ai/api/anthropic` | anthropic | glm |
  | `deepseek` | DeepSeek | `https://api.deepseek.com/anthropic` | anthropic | deepseek |
  | `moonshot` | Moonshot (Kimi) | `https://api.moonshot.ai/anthropic` | anthropic | kimi |
  | `openai` | OpenAI | `https://api.openai.com/v1` | openai | gpt |
  | `gemini` | Google Gemini | `https://generativelanguage.googleapis.com/v1beta/openai` | openai | gemini |
  | `openrouter` | OpenRouter | `https://openrouter.ai/api/v1` | openai | — (пользователь вписывает) |

  Список живёт в ядре: экран только показывает его.
- `config.Origin(baseURL) (string, error)` — `scheme://host[:port]` в нижнем регистре, без пути. Это ключ хранилища.

### 2. Хранилище ключей — пакет `internal/core/secrets`
```go
type Store interface {
    Get(ctx, origin string) (key string, ok bool, err error)
    Set(ctx, origin, key string) error
    Delete(ctx, origin string) error
}
```
- `Keychain{Program string}` (macOS, программа `/usr/bin/security`):
  - элемент `generic-password`, сервис `OpenFibe API key`, учётная запись — origin;
  - `Get`: `security find-generic-password -s <service> -a <origin> -w`. Код 44 (нет элемента) — `ok=false`;
  - `Set`: `security -i`, в stdin строка `add-generic-password -U -s "<service>" -a "<origin>" -w "<key>"`. Ключ не попадает в аргументы;
  - `Delete`: `delete-generic-password`, отсутствие элемента — не ошибка;
  - процессы — в своей группе, срок 10 с, текст ошибки без ключа (stdout/stderr в ошибку не берутся).
- `File{Path string}` (прочие системы): YAML `origin: key`, запись во временный файл `0600` и `rename`, чтение отказывает, если права шире `0600`.
- Ключ проверяется до записи: 1–4096 символов, только печатные ASCII без пробелов и кавычек. Это защищает строку `security -i` и YAML.
- Выбор реализации — в корне сборки приложения (`gui/internal/app`) по `runtime.GOOS`. Синглтонов и `init()` нет.

Альтернатива — пакет `go-keyring`. Его отвергли: на macOS он тоже вызывает `security`, но передаёт пароль аргументом.

### 3. Клиент: `native.API` и формат запроса
- `StreamRequest` получает `Format string` и `APIKey string`.
- Формат `anthropic`:
  - без ключа заголовки прежние;
  - с ключом — `x-api-key: <key>` и `Authorization: Bearer <key>`;
  - origin `https://api.anthropic.com` получает только `x-api-key` (решение 4 proposal).
- Формат `openai` — `openai.go`:
  - запрос `POST <base_url>/chat/completions`, `Authorization: Bearer <key>` при ключе;
  - тело: `model`, `messages`, `tools` (`{"type":"function","function":{name, description, parameters}}`), `max_completion_tokens`, `stream: true`, `stream_options: {"include_usage": true}`.
- Перевод истории (`toOpenAI`):
  - `system` — первое сообщение роли `system`;
  - сообщение `user`: блоки `tool_result` дают сообщения роли `tool` (`tool_call_id`, текст результата; блоки текста внутри склеиваются), идут первыми. Блоки `text` — одно сообщение `user` после них;
  - сообщение `assistant`: текстовые блоки склеиваются в `content`, `tool_use` — в `tool_calls` (`arguments` — JSON входа строкой), `thinking` и `redacted_thinking` отбрасываются.
- Разбор потока (`readOpenAIStream`), строки `data:`:
  - `choices[0].delta.content` — событие `StreamText`, блок `text`;
  - `delta.reasoning_content` и `delta.reasoning` — `StreamThinking`, блок `thinking` без подписи;
  - `delta.tool_calls[i]` — по `index`: первый кусок с `id` и `function.name` даёт `StreamToolStart`, `function.arguments` копится. Пустые аргументы — `{}`, нет `id` — `call_<n>`;
  - `finish_reason`: `tool_calls` (или `stop` при собранных вызовах) — `tool_use`, `length` — `max_tokens`, `stop` — `end_turn`, прочее — как есть;
  - `usage` (последний присланный): `InputTokens = prompt_tokens − cached`, `CacheReadInputTokens = prompt_tokens_details.cached_tokens`, `OutputTokens = completion_tokens`;
  - конец — `data: [DONE]` или конец потока после `finish_reason`. Конец до `finish_reason` — обрыв с повтором;
  - кусок с полем `error` — `ModelError`.
- Порядок блоков ответа: рассуждения, текст, вызовы. Номера блоков (`Index` событий) — по порядку появления, как у Anthropic.
- Отказ со статусом: тело `{"error":{...}}` или `[{"error":{...}}]` (Gemini), иначе начало тела. Повтор при 429 и 5xx — как раньше.
- `native.ListModels(ctx, client, baseURL, format, key)`: `GET <base>/v1/models` (`anthropic`) или `GET <base>/models` (`openai`) с теми же заголовками, ответ `{"data":[{"id":…}]}`. Ошибка называет адрес и код, но не ключ.

Альтернатива — второй клиент и вторая история в формате OpenAI. Её отвергли: сжатие, откат, учёт контекста и Claude работают с блоками Anthropic.

### 4. Чат
- `chat.Options.Keys secrets.Store`; `nil` — ключей нет.
- `Service.model`, ветка `p.Kind == config.KindAPI`:
  - ключ ищется по `config.Origin(p.BaseURL)`;
  - платный профиль без ключа — ошибка `no API key is saved for <origin>; add it in Settings → Models`;
  - ключ кладётся в `turnModel.key` (в историю и события не попадает).
- Запросы хода и сжатия (`turn.go`, `context.go`) передают `Format` и `APIKey`.
- `Service.Models` добавляет профили `api`. `Unavailable`: «the profile has no base_url or model» либо «no API key is saved for <origin>» (только у платных); проверка хранилища — без сети.
- `window`: у `api` — только `ContextWindow` профиля, `serverWindow` не зовётся: сервис без ключа ответит 401, а ключ туда отдавать незачем.
- `tooLong` дополняется признаками формата `openai`: `maximum context length` (OpenAI, OpenRouter), `context_length_exceeded` (код OpenAI), `too many tokens`, `input token count` (Gemini). Сжатие работает над хранимыми блоками, перевод в `openai` идёт после него, поэтому повтор после сжатия одинаков для обоих форматов.
- `paidReadingPrompt` работает и для `api` (условие — полоса `paid`).
- Рассуждения формата `openai` хранятся блоком `thinking` с пустой подписью и меткой `"format": "openai"`. В запрос формата `anthropic` профиля `api` такой блок не идёт: API Anthropic отвергает неподписанный блок. Рассуждения без подписи от серверов с API Anthropic (так отвечает и стенд) остаются: сервис может ждать их обратно в цикле инструментов. Живая проверка показала, что стенд в формате `anthropic` тоже отдаёт `thinking` без подписи, поэтому правило по одной пустой подписи было бы слишком широким.
- Сбой хранилища (связка заблокирована, файл с правами шире `0600`) — причина недоступности в списке и ошибка хода `read API key for <origin>: …`. «Ключа нет» — только при штатном отсутствии.
- Отказ сервиса с ключом (401, 403) — обычный сбой модели с текстом ответа сервиса. Тело ответа ключ не повторяет, а заголовки в текст ошибки не идут.
- Платность хода — по полосе профиля, как у стенда: `lane: free` у сервиса за деньги — выбор пользователя. Форма ставит `paid` всем сервисам из списка, `free` можно выбрать только у «Other».

### 5. Приложение
- `app.Open` собирает хранилище: `secrets.Keychain{Program: "/usr/bin/security"}` на `darwin`, иначе `secrets.File{Path: <globalDir>/api-keys.yaml}`. Оно передаётся в `chat.Options.Keys` и в `SettingsAPI`.
- `SettingsAPI`:
  - `APIServices() []config.APIService`;
  - `HasAPIKey(baseURL) (bool, error)`, `SetAPIKey(baseURL, key) error`, `DeleteAPIKey(baseURL) error`;
  - `ServiceModels(ctx, baseURL, format) ([]string, error)` — ключ берётся из хранилища;
  - `Check` для `api` — `ServiceModels` и наличие `model` в списке, без платного вызова.

  Ключ из ядра наружу не отдаётся ни одним методом.
- Форма «New API model» (`ProfilesSection.tsx`):
  - выбор сервиса из `APIServices` или «Other». У «Other» поля адреса, формата и флажок «My own server (free)»;
  - поле ключа `type=password`: при сохранении профиля непустое поле пишется через `SetAPIKey`. Для сохранённого ключа — надпись «Key saved» и кнопка «Remove key»;
  - кнопки «Ask the service» (после ключа) и «Model» (список или ввод), семейство (из сервиса), окно контекста;
  - YAML получает `kind: api`, `base_url`, `format` (только `openai`), `model`, `family`, `lane`, `context_window`;
  - правка существующего профиля `api` показывает те же поля, кроме сервиса.

## Risks / Trade-offs

- [Сервис меняет адрес или формат совместимости] → адрес виден и правится в профиле. Список сервисов — данные ядра, правятся одной строкой.
- [Модели с рассуждениями (DeepSeek, Kimi) в формате `openai` иногда ждут `reasoning_content` обратно в цикле инструментов] → готовые сервисы с API Anthropic идут в формате `anthropic`, где рассуждения возвращаются блоком `thinking`. Формат `openai` их отбрасывает.
- [`security -i` разбирает строку как командную оболочку] → ключ проходит белый список символов, а origin строит `config.Origin` из разобранного URL.
- [Платный ход без кэша дороже] → решение 9 proposal; счёт токенов виден в диалоге.
- [Запуск живой проверки стоит денег] → живая проверка только на бесплатном сервере в формате `openai` (llama.cpp или vLLM стенда отдают `/v1/chat/completions`), а платные сервисы проверяются тестами на `httptest`.

## Migration Plan

Конфиги без `kind: api` не меняются. Откат — удалить профиль `api`. Ключи остаются в связке ключей до «Remove key».
