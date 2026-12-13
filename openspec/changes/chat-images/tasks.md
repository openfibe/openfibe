## 1. Признак картинок (`config`, `stand`)

- [x] 1.1 Тесты `config`: сценарии «Явный запрет», «Неверное значение» (ошибка называет профиль и `images`)
- [x] 1.2 `config.Profile.Images *bool`, ошибка разбора с именем профиля
- [x] 1.3 Тесты `stand`: `Probe` заполняет `Images` по `data[0].architecture.input_modalities` («Стенд сообщает картинки», «Стенд без картинок», «Стенд не сообщает»)
- [x] 1.4 `stand.ProbeResult.Images`

## 2. Инструменты (`native/tools`, `mcpserve`)

- [ ] 2.1 Тесты `tools`: `SniffImage` (PNG, JPEG, GIF, WebP; BMP и текст — нет); `read_file` картинки с `Images` (результат с `Image` и строкой пути, типа и размера), больше 3,75 МиБ — ошибка с `3.75 MB`, без `Images` — строка без данных; `offset`/`limit` для картинки не действуют; прочие бинарные файлы — как раньше
- [ ] 2.2 `tools.SniffImage`, `MaxImageBytes`, `Result.Image`, `Options.Images`, `read_file`
- [ ] 2.3 Тест `mcpserve`: результат с картинкой даёт часть `image` с `data` и `mimeType`
- [ ] 2.4 `mcpserve.Result.Image`

## 3. Хранение (`chat/history`)

- [ ] 3.1 Тесты: миграция с прежней версии схемы («Диалог до картинок»), `PutImage`/`Image` (повтор — одна строка), удаление диалога удаляет картинки («Удаление диалога»)
- [ ] 3.2 Миграция таблицы `images`, `PutImage`, `Image`

## 4. Формат `openai` (`native`)

- [ ] 4.1 Тесты `toOpenAI`: картинка пользователя → `image_url` с `data:` («Картинка в формате OpenAI»); картинки `tool_result` → текст в `tool` и одно сообщение `user` после всех `tool` («Чтение картинки в формате OpenAI»); сообщения без картинок — строкой, как раньше
- [ ] 4.2 `toOpenAI`, `oaiMessage.Content any`

## 5. Диалог (`chat`)

- [ ] 5.1 Тесты ввода: «Снимок экрана», «Только картинка», «Неподходящий формат», «Больше 10 картинок», «Формат по содержимому», «Слишком большая картинка», «Упоминание картинки», «Картинка в очереди», «Отправка картинки» (модель с `images: false`), признак стенда через пробу
- [ ] 5.2 `Send(..., images ...ImageInput)`, проверки, `PutImage`, `Queued.Images`, `compose` с картинками, `attachments` с картинками, `acceptsImages`, `Service.Image`, `ImageLimits`
- [ ] 5.3 Тесты запроса: «Чтение картинки» (anthropic), «Предел картинок в запросе» (25 → 20 и 5 отметок), «Смена модели», «Смена модели с очередью», «Сжатие с картинкой», «Картинка у субагента» (исполнитель поиска получает инструменты без `Images`), оценка размера считает картинку
- [ ] 5.4 `withImages` в `ask` и `summarize`, `toolResult.Content any`, `read_file` оркестратора с `Images`, `size` с картинками, `textsOf`/`transcript`/`resultText` для массива в `tool_result`
- [ ] 5.5 Тесты Claude на поддельном `claude`: «Картинка для Claude» (`--input-format stream-json`, блок `image` на stdin), без картинок — прежний текстовый ввод, «Пересказ для новой сессии Claude», «Картинка у Claude» (MCP-результат с `image`), модель Claude с `images: false` — текст без данных
- [ ] 5.6 `claudePlan`/`claudeOnce` с вводом `stream-json`, `mcpCall` с картинкой

## 6. Приложение (`gui`)

- [ ] 6.1 Тесты `gui/internal/app`: `Send` с картинками и `Image` через привязку, `ImageLimits`
- [ ] 6.2 Привязки `ChatAPI.Send` (картинки), `Image`, `ImageLimits`; регенерация привязок Wails
- [ ] 6.3 Тесты фронтенда: `fitSize`, цикл кодирования (как есть / PNG / JPEG по качеству / BMP перекодируется); композер — вставка («Вставка снимка экрана»), «Удаление миниатюры», «Перетащили не картинку», «Рой с картинкой», отправка уходит в `Send` с картинками; лента — «Картинка в ленте» (миниатюра пользователя и `read_file`, щелчок открывает целиком)
- [ ] 6.4 Композер, подготовка картинок, `ChatImage`, `items.ts`

## 7. Документация и проверка

- [ ] 7.1 README: картинки в диалоге, поле `images`
- [ ] 7.2 Гейт (`go build/vet/test -race`, `scripts/check-gui.sh`, `openspec validate --strict`); живая проверка на стенде через `chat.Service`: сообщение с картинкой и `read_file` картинки в форматах `anthropic` и `openai`; одна короткая проверка ввода `stream-json` у `claude --model haiku` с картинкой 32×32 во временном каталоге
