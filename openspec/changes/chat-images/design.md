## Context

Как сейчас:
- Сообщение пользователя — только текст: `Service.Send(ctx, id, text)`. Очередь хранит `Queued{ID, Text}`. `compose` собирает из текста блоки `text`: слова пользователя, файлы `@`, скиллы.
- История лежит в `sessions.db` блоками Anthropic. `modelMessages` и `request` собирают из неё запрос. `turnModel.stream` (из chat-any-model) добавляет формат и ключ, и запрос уходит через `native.StreamClient`.
- `read_file` (`native/tools`) читает любой обычный файл как текст, PNG превращается в мусор. Тот же набор инструментов у роя (`native`), у субагентов поиска (`Explorer` — тот же исполнитель `native`) и у оркестратора диалога.
- Claude ведёт ход процессом `claude -p`. Промпт — текст на stdin, инструменты идут через MCP-сервер `mcpserve`, и его результат — только текст.
- Формат `openai` (`toOpenAI`) берёт из сообщений пользователя только `text` и `tool_result`.
- Окно получает историю целиком (`Open` → `Messages` с `Content`). Лента (`feed/items.ts`) показывает у пользователя только блоки `text`.

Проверено на стенде 2026-12-14. Модель `qwen/qwen4-35b-a3b` отвечает на картинку правильно в четырёх случаях:
- блок `image` в формате Anthropic;
- `image_url` в формате Chat Completions;
- картинка внутри `tool_result` (Anthropic);
- текст в сообщении `tool` и картинка следующим сообщением `user` (Chat Completions).

`/v1/models` стенда отдаёт `architecture.input_modalities`.

## Goals / Non-Goals

**Goals:**
- картинки во вводе (вставка, перетаскивание, `@`) и в `read_file` оркестратора;
- оба формата и Claude;
- понятный отказ для модели без картинок;
- история хранит ссылки на картинки, а не их данные.

**Non-Goals:**
- уменьшение картинок в ядре;
- картинки у роя и субагентов;
- картинки в черновике;
- вывод картинок моделью;
- PDF и другие документы.

## Decisions

### 1. Признак картинок
- `config.Profile.Images *bool` (`yaml:"images"`). Ошибка разбора называет профиль и поле.
- `stand.ProbeResult.Images *bool` — из `architecture.input_modalities` первой модели ответа: есть `image` → `true`, список без него → `false`, списка нет → `nil`.
- `chat.(*Service).acceptsImages(ctx, p) (bool, error)` решает так:
  - задано поле профиля — оно;
  - `isClaude` → `true`;
  - `local_stand` — по пробе, `nil` или ошибка пробы → `true`; проба одна на ход (таймаут клиента стенда 5 с) и одна на отправку с картинкой;
  - `api` → `true`.

  Недоступность стенда сообщит сам ход (proposal, решение 13).

### 2. Картинка в инструментах
- `tools.SniffImage(data []byte) (mediaType string, ok bool)` распознаёт по `http.DetectContentType` только `image/png`, `image/jpeg`, `image/gif`, `image/webp`. `tools.MaxImageBytes = 3_932_160` (3,75 МиБ).
- `tools.Result.Image *Image{MediaType string; Data []byte}`, `tools.Options.Images bool`.
- `read_file` распознаёт картинку по первым 512 байтам, `offset` и `limit` для неё не действуют:
  - `Images` включён, размер в пределе → `Result{Content: "<path>: image/png, 12345 bytes", Image}`;
  - `Images` включён, больше предела → ошибка `image "<path>" is larger than 3.75 MB (N bytes)`;
  - `Images` выключен (рой, субагенты) → текст `"<path>" is an image (image/png, N bytes); read_file shows images only to the dialogue orchestrator`, без ошибки.

  Последнее меняет поведение и у кандидатов роя: вместо мусора они получают ту же строку (решение 8 proposal'а дополнено здесь). Остальные бинарные файлы читаются как раньше.
- `mcpserve.Result.Image *Image` → содержимое ответа `[{"type":"text",…},{"type":"image","data":<base64>,"mimeType":…}]`.

### 3. Хранение
- Миграция схемы `history`: таблица `images(session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE, id TEXT NOT NULL, media_type TEXT NOT NULL, data BLOB NOT NULL, PRIMARY KEY (session_id, id))`. `id` — sha256 данных (hex). Повтор той же картинки — одна строка.
- `Store.PutImage(ctx, session, mediaType, data) (id, error)`, `Store.Image(ctx, session, id) (mediaType string, data []byte, err)`.
- Блок истории: `{"type":"image","image":"<id>","media_type":"image/png","name":"shot.png"}`. Он стоит:
  - в сообщении пользователя — после текста и перед блоками файлов и скиллов;
  - в `tool_result` — `content` массивом `[{"type":"text",…}, <блок>]`.

  `toolResult.Content` становится `any`: строка, как раньше, или массив.
- Картинки убранной из очереди или откаченной части остаются в таблице до удаления диалога. Это та же цена, что у откаченных сообщений.

### 4. Ввод
- `Service.Send(ctx, id, text string, images ...ImageInput) error`, `ImageInput{Name string; Data []byte}`. Существующие вызовы не меняются.
- Проверки по порядку, все до записи и до очереди:
  1. текст пуст и картинок нет → прежняя ошибка;
  2. картинок больше 10 → `send message: at most 10 images per message`;
  3. каждая проверяется `SniffImage` и пределом: `image "<name>": only PNG, JPEG, GIF and WebP images are supported` / `image "<name>" is larger than 3.75 MB`;
  4. картинки из `@` проверяются по тем же правилам: `attachments` возвращает тексты и картинки;
  5. есть картинки, а `acceptsImages` = `false` → `send message: model <name> does not accept images; choose another model or remove the images`.
- Прошедшие проверку картинки сразу пишутся `PutImage`. `Queued` получает `Images []ImageRef{ID, Name, MediaType}`, а очередь в событиях несёт ссылки, не данные.
- `compose` принимает элементы очереди: текст (если не пуст), блоки картинок, файлы, картинки из `@`, скиллы. Картинка из `@` пишется `PutImage` в `compose`, имя — путь.
- `ProposeSwarm` не меняется. Окно не даёт отправить рою, пока в поле есть картинки.

### 5. Запрос
- `size` считает блок картинки за 6400 байт (≈1600 токенов при обычных 4 байтах на токен). Оценка сжатия видит картинки.
- `(*turnRun).withImages(msgs []native.Message) ([]native.Message, error)` — единственная точка, где ссылки становятся данными. Её зовут перед каждой отправкой модели в `ask` и для ввода `stream-json` Claude. Видит ли модель картинки — `imagesShown()`, один раз за ход. Предел — 20 картинок и 20 МБ данных от конца запроса.
  - Обход идёт с конца. Пока `show` и модель принимает картинки, первые 20 ссылок с конца заменяются блоком `{"type":"image","source":{"type":"base64","media_type":…,"data":…}}`.
  - Остальные ссылки заменяются блоком `text` `[image <name>: not shown — <причина>]`. Причины: `the model does not accept images`, `only the last 20 images are sent`, `only the last 20 MB of images are sent`, `the image is no longer stored`. Пересказ (сжатие, новая сессия Claude) данных не получает: `transcript` пишет `[image <name>]`.
  - Блок внутри `tool_result` заменяется там же.
- Формат `anthropic` отправляет результат как есть.
- `toOpenAI` для формата `openai`:
  - пользовательское `image` с `source.base64` → часть `{"type":"image_url","image_url":{"url":"data:<mt>;base64,<data>"}}`. Сообщение с картинкой получает `content` массивом частей, без картинок остаётся строкой, как раньше;
  - картинки из `tool_result` одного сообщения собираются в одно сообщение `user` сразу после всех его сообщений `tool`: `[{"type":"text","text":"Images from tool results:"}, …]`. Chat Completions не принимает картинки в сообщении `tool`, а сообщение `user` между двумя `tool` ломает связь с `tool_calls`.

  `oaiMessage.Content` становится `any`: строка или массив частей.

### 6. Claude
- В `claudePlan` новые сообщения (`news`, хвост для `--resume`) собираются блоками, а не строкой. Если среди них есть картинка:
  - `claude` запускается с `--input-format stream-json`;
  - на stdin идёт одна строка `{"type":"user","message":{"role":"user","content":[…]}}` с текстом и картинками (`withImages` со `show=true`, предел 20).

  Без картинок ввод прежний: обычный текст.
- Пересказ (`transcript`) показывает картинку отметкой `[image <name>]`.
- `mcpCall`: результат `exec` с `Image` при модели с картинками идёт в `mcpserve.Result.Image`. При модели без картинок идёт текст `Content` и строка `the current model does not accept images`. В историю результат пишется блоком-ссылкой, как в локальном цикле.

### 7. Окно
- `ChatAPI.Send(ctx, id, text string, images []chat.ImageInput)`; `[]byte` в Wails приходит строкой base64.
- `ChatAPI.Image(ctx, session, id) (chat.ImageData{MediaType, Data}, error)` — через `Service.Image`.
- `ChatAPI.ImageLimits() chat.ImageLimits{MaxBytes, MaxSide, MaxCount, Types}` — пределы ядра (`tools.MaxImageBytes`, 1568, 10, четыре типа). Окно своих чисел не держит.
- Композер:
  - картинки поля хранятся в карте модуля по id диалога и живут, пока открыто окно;
  - `onPaste` и `onDrop` берут файлы `image/*`. Другие файлы не прикладываются, у поля появляется подсказка `Only images can be attached; mention project files with @`;
  - подготовка — чистая функция `fitSize(w, h, maxSide)` и цикл кодирования с внедряемым кодировщиком (`canvas.toBlob`). Картинка в допустимом типе, в пределах размера и стороны уходит как есть. Иначе: PNG, затем JPEG 0.9, 0.8, 0.7, пока данные не уложатся в `MaxBytes`. Тип вне `Types` (BMP, HEIC) всегда перекодируется;
  - миниатюры показываются над полем, у каждой кнопка `×`;
  - кнопка роя `disabled` с `title` `The swarm takes text only`.
- Лента: `items.ts` достаёт ссылки на картинки из сообщений пользователя и из `tool_result`. Компонент `ChatImage` грузит данные `backend.chat.Image` и держит их в кэше по id. Щелчок открывает `<dialog>` с картинкой целиком, Esc закрывает.

### 8. Субагенты и рой
`Explorer` и исполнитель `native` роя создают инструменты без `Images` и получают строку из §2. `start_swarm` и `ProposeSwarm` передают только текст.

## Risks / Trade-offs

- **Ввод `stream-json` у `claude` раньше не использовался.** Тесты идут на поддельном `claude` (`fakeclaude_test.go`), поэтому одна живая проверка нужна: короткий запрос `--model haiku` с картинкой 32×32 во временном каталоге. Если формат не принят, Claude получает картинки сообщения отметками, а решение записывается в proposal.
- **Размер базы растёт с картинками.** Предел 3,75 МБ на картинку и удаление вместе с диалогом. Очистки старых картинок нет.
- **Модель по API без поля `images`, которая картинок не принимает**, отвечает отказом сервиса. Пользователь видит текст отказа и может задать `images: false`.
- **`toolResult.Content any`** меняет форму JSON только для результатов с картинкой. Старые записи остаются строками, и чтение (`resultText`, `textsOf`, лента) обязано понимать обе формы.

## Migration Plan

Миграция схемы `sessions.db` только добавляет таблицу. Старые диалоги без картинок не меняются. Отката схемы нет, как и у прежних миграций.
