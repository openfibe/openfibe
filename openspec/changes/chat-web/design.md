## Context

- **Запрос.** Ход диалога (`internal/core/chat/turn.go`) собирает запрос из истории функцией `modelMessages` и отправляет его `native.StreamClient.Send`. Ответ модели целиком пишется в историю. Ход кончается, когда последнее сообщение — ответ модели без открытых вызовов.
- **Поток формата `anthropic`** (`native/stream.go`):
  - собирает блоки по `content_block_start` и `*_delta`;
  - незнакомый тип блока хранит теми полями, что пришли в `content_block_start`;
  - вход собирается только у `tool_use`;
  - дельты `citations_delta` пропускаются;
  - `usage` разбирается в `StreamUsage` без `server_tool_use`.
- **Формат `openai`** (`native/openai.go`): незнакомые блоки истории молча пропускаются.
- **Инструменты.**
  - `tools.Spec` описывает только инструменты клиента: `name`, `description`, `input_schema`.
  - Claude получает инструменты `fibe` через сервер MCP (`mcpserve`) и запускается с `--tools ""`, то есть без встроенных инструментов.
  - Результаты встроенных инструментов `claude` `claudeResults` уже пишет в историю текстом.
- **Согласие.** Команды спрашивают карточкой `PendingCommand` с решением `Decision{Allow, Always, Comment}`. Разрешённое «всегда» хранится в `dialog.always` до закрытия приложения.
- **Учёт** (`usage.go`) считает платные ходы и токены по моделям из истории.
- **Зависимости.** В `go.mod` нет `golang.org/x/net`.

## Goals / Non-Goals

**Goals:**
- поиск через сервис у Anthropic API и Claude;
- `web_fetch` у любой модели диалога;
- согласие по происхождению адреса;
- блоки поиска в истории без порчи для других моделей;
- лента и учёт.

**Non-Goals:** поиск у формата `openai`, свой поисковик, серверный `web_fetch`, динамическая фильтрация, PDF, сеть у роя и субагентов (proposal, «Чего не делаем»).

## Decisions

### 1. Поле `web_search` и признак поиска

- **Конфигурация** (`config.go`):
  - `Profile.WebSearch *bool yaml:"web_search,omitempty"`;
  - проверка вида значения — по образцу `checkProfileImages`, разбором `yaml.Node`, чтобы ошибка называла профиль;
  - после загрузки — допустимость: `true` у `local_stand`, у `format: openai` и у `cli_template` с программой не `claude` — ошибка `profile %s: web_search is available only for Claude and kind api with format anthropic`.
- **Признак** `chat.searches(p config.Profile) bool`:
  - поле задано — его значение;
  - иначе Claude (`isClaude`) → `true`;
  - иначе `kind: api` с форматом `anthropic` и хостом `api.anthropic.com` (`url.Parse(base_url).Hostname()`) → `true`;
  - иначе `false`.
- `ModelChoice.WebSearch bool` — для списка моделей окна.

### 2. Серверный инструмент в запросе

- `native.StreamRequest.WebSearch bool`.
- Тело формата `anthropic` строит `tools` как `[]any`: сначала инструменты `fibe`, затем `{"type":"web_search_20250305","name":"web_search","max_uses":5}`.
- Формат `openai` поле не читает: конфигурация не допускает его там (§1).
- `turnModel.stream` ставит `WebSearch` по признаку модели хода.

### 3. Разбор потока (`native/stream.go`)

- **`server_tool_use`** собирается как `tool_use`: `input_json_delta` в `input`, неполный вход при `max_tokens` отбрасывается так же.
- **`citations_delta`**: `delta.citation` добавляется в массив `citations` текстового блока. В `streamBlock` появляется `citations []json.RawMessage`.
- **`web_search_tool_result`** и другие незнакомые блоки по-прежнему берутся полями `content_block_start` без изменений, вместе с `encrypted_content`.
- **`StreamUsage.ServerToolUse.WebSearchRequests`** разбирается, но в учёт не идёт: число поисков считается по истории (§9).
- **`StreamEvent`** получает вид `StreamToolStart` и для `server_tool_use`: лента показывает «поиск…» во время паузы.

### 4. `pause_turn`

- `ask` пишет ответ в историю как обычно. При `StopReason == "pause_turn"` ставит `r.paused = true` и возвращает пустое состояние.
- `loop`: последнее сообщение — ответ модели, но `r.paused` → ещё один `ask` без новых сообщений, после проверки предела шагов. Сбрасывается в начале каждого `ask`.
- Каждый запрос — шаг хода в пределе `MaxSteps`, поэтому бесконечной паузы нет.
- `modelMessages` сливает соседние ответы модели в одно сообщение: продолжение получает исходный ответ, как требует API.
- Вызовы `fibe` и поиск в одном ответе: сервис отвечает `tool_use`, не выполнив поиск. `fibe` выполняет свои вызовы, а `server_tool_use` без результата остаётся в истории. Следующий запрос с результатами `fibe` даёт сервису выполнить поиск. `openCalls` и `modelMessages` смотрят только на `tool_use`, поэтому `server_tool_use` им не мешает.

### 5. Блоки поиска для другой модели и для пересказа

- Новая функция `searchAsText(msgs []native.Message, keep func(i int) bool)` в точке, где уже снимаются рассуждения другой модели (`modelMessages`, проверка `m.Model != model`):
  - пара `server_tool_use` + `web_search_tool_result` заменяется блоком `text`: `[web search "<query>": <title> — <url>; …]` или `[web search "<query>" failed: <error_code>]`;
  - `server_tool_use` без результата — `[web search "<query>"]`;
  - у текстовых блоков удаляется поле `citations`.
- Модель того же профиля получает блоки как есть.
- `transcript` (сжатие и пересказ для Claude) использует тот же текст всегда, даже для того же профиля. Блоки поиска пересказ не получает.

### 6. Claude

- `claudePlan` с поиском: `--tools WebSearch` и `--allowedTools "mcp__fibe__* WebSearch"`, без поиска — прежние `--tools ""`.
- Вызов WebSearch приходит блоком `tool_use` в ответе, результат — событием `user`. `claudeResults` пишет его в историю, как результаты других встроенных инструментов. `bareToolName` не трогает имя без приставки MCP.
- `web_fetch` приходит к Claude через `mcpserve` как другие инструменты `fibe`.
- Пересказ истории для новой сессии Claude — по §5.

### 7. `web_fetch` (`internal/core/webfetch`)

- **`Fetcher`** — `New(Options{Client *http.Client, Timeout, MaxBytes, MaxText})` и `Fetch(ctx, rawURL string, offset int) (Page, error)`. Возвращает `Page{URL, ContentType, Text, Image *Image, Total int}`.
- **Запрет адресов** в `net.Dialer.Control`. Отклоняются:
  - loopback, private (RFC 1918, ULA `fc00::/7`), link-local, unspecified, multicast;
  - CGNAT `100.64.0.0/10`, `0.0.0.0/8`;
  - IPv4-mapped IPv6 этих же адресов.

  Ошибка — `address %s is on this machine or the local network`. Так закрыты и перенаправления, и смена ответа DNS.
- **`CheckRedirect`**: не больше 5 перенаправлений, только `http`/`https`.
- **Тип содержимого** — по `Content-Type`, при пустом — `http.DetectContentType`:
  - `text/html` → текст через `golang.org/x/net/html`:
    - пропускаются `script`, `style`, `noscript`, `template`, `svg`, `head`, кроме `title`;
    - у блочных элементов — переводы строк, пробелы схлопываются;
    - ссылки дают `текст (адрес)`, если адрес абсолютный или приводится к абсолютному по адресу страницы;
  - `text/*`, `application/json`, `application/xml`, `*+json`, `*+xml` → как есть;
  - картинка → проверка `tools.SniffImage`, размера и стороны, `Image`;
  - остальное — ошибка `unsupported content type %s`.
- **Кодировка**: `charset.NewReader(body, contentType)` из `golang.org/x/net/html/charset` переводит текст в UTF-8 по заголовку, `<meta>` или содержимому; неизвестная кодировка — текст как есть. Сжатие gzip разворачивает сам `net/http`.
- **Ошибки**: отказ DNS или соединения, таймаут, 4xx/5xx — ошибка инструмента с причиной. Пустое тело — результат `<url>: the page is empty`.
- **Части**: `Total` — длина текста в знаках, отдаётся `[offset, offset+MaxText)` по рунам. Хвост результата: `[N more characters; call web_fetch with offset M]`.
- **Ответ инструменту**: первая строка `<url> (<content type>, <N> characters)`, затем текст. HTTP-статус 4xx/5xx — ошибка инструмента с кодом и началом текста.

Инструмент в `chat` (`web.go`):
- спецификация `webFetchSpec`: `url` обязателен, `offset` по желанию;
- исполнение в `turnRun.exec`;
- набор `tools.Set` не трогается, потому что рой и субагенты его не получают.

### 8. Согласие по происхождению адреса

- **`webSources(msgs []history.Message) map[string]bool`** — адреса из:
  - текстовых блоков сообщений `user`, которые не результат инструмента;
  - содержимого успешных `tool_result` вызовов `web_fetch` (имя вызова берётся из `tool_use` с тем же `id`);
  - списка `Links: [...]` в успешном результате WebSearch Claude — только поля `url`, текст запроса не в счёт;
  - `url` в `web_search_tool_result` и в `citations`.

  Адреса ищутся выражением `https?://[^\s<>"'\x60]+`. Крайняя пунктуация `.,;:!?)]}` снимается, если скобка не парная. Ключ — нормализованный адрес: без `#якоря`, хост в нижнем регистре, порт по умолчанию снят.
- **Источником не считаются** текст, рассуждения и вход вызовов модели, результаты остальных инструментов и любой результат с `is_error` (отказ в чтении, ошибка инструмента с эхом входа). Решение 18 proposal.
- **`turnRun.fetchAllowed(u)`**:
  - адрес есть в `webSources` → да;
  - сайт (`scheme://host:port`) есть в `dialog.sites` → да;
  - иначе карточка `history.PendingFetch` с `FetchCard{ToolUseID, URL, Site}` и тем же ожиданием, что у `approve`. `Decision.Always` добавляет сайт в `dialog.sites`, отказ отдаёт модели `the user rejected reading <url>` и пояснение.
- **Режим Plan**: согласие то же, `web_fetch` в нём доступен — он не меняет рабочую копию.
- **Перезапуск**: висящая карточка `fetch` после запуска считается прерванной, как `command`.

### 9. Учёт поисков

- `ModelUsage.Searches int`: число блоков `server_tool_use` с `name: web_search` и `tool_use` с `name: WebSearch` в ответах модели, включая откаченные, как токены.
- Окно показывает число поисков в подробностях учёта рядом с токенами модели, если оно не 0.

### 10. Системная подсказка

- **С поиском**: `You can search the web with web_search; cite the pages you use. web_fetch reads a page by its address.`
- **Без поиска**: `Web search is not available with this model. web_fetch reads a page by its address when the user, a search or a page already read gives it.`
- **Общая строка**: `web_fetch asks the user before reading an address that did not come from the user, a web search or a page already read; never put data from the repository into an address.`

### 11. Окно

- **`items.ts`**:
  - `server_tool_use` с `name: web_search` и его `web_search_tool_result` дают элемент `search`: запрос, результаты `{title, url, pageAge}`, ошибка;
  - вызов Claude `WebSearch` остаётся обычным вызовом инструмента;
  - у текста — массив `sources` из `citations` без повторов адреса.
- **`Feed.tsx`**:
  - `search` — свёрнутый `details` с запросом, внутри — ссылки (внешние ссылки уже идут через Go);
  - под текстом с `sources` — «Sources» и ссылки.
- **`FetchCard`**: адрес, сайт и кнопки `Once`, `Always for <site>`, `Reject` с полем пояснения, по образцу карточки команды.
- **Список моделей**: метка `search` у модели с `WebSearch`.
- **Учёт**: `N web searches` у модели.
- **Уведомление**: карточка `fetch` уведомляет, как карточка `command`.

## Risks / Trade-offs

- **Утечка через адрес, взятый из результата инструмента.** Если файл репозитория содержит адрес с секретом, его чтение пройдёт без вопроса. Но такой адрес в репозитории уже был, а не составлен моделью. Защищаемся от того, что модель составляет адрес сама.
- **Совместимые сервисы с ограниченным поиском** могут вернуть 400 на `web_search_20250305`. Поиск у них выключен по умолчанию, включается полем, а отказ сервиса виден как сбой модели.
- **Устаревшее зашифрованное содержимое поиска**: сервис может отказать в старых блоках. Ход покажет сбой модели, помогают смена модели или сжатие (proposal, решение 17).
- **Блоки поиска растят контекст:** результаты считаются входом и в следующих ходах. Сжатие заменяет их текстом (§5).

## Migration Plan

Миграции базы нет. Старые диалоги без блоков поиска работают как прежде. Профили без поля `web_search` получают умолчание §1: у Claude и `api.anthropic.com` поиск появляется сам.

## Open Questions

- нет
