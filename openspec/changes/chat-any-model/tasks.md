## 1. Конфиг (`config`)

- [x] 1.1 Тесты `config`: «Профиль GLM», «Нет модели» (и нет `base_url`), «Неизвестный формат», «Формат у стенда», «Исполнитель у профиля API», «Профиль API платной ролью», «Профиль API ролью режима», «Профиль API оркестратором режима», «Профиль API в репозитории», «Свой сервер по API»; `Origin` (регистр, порт, путь); `APIServices` (адреса разбираются, форматы известны)
- [x] 1.2 `config`: `Profile.Format`, проверки профиля `api` в `readLayer` и `checkRepoLayer`, запрет ролей роя после слияния, `Origin`, `APIServices`

## 2. Хранилище ключей (`secrets`)

- [x] 2.1 Тесты `secrets`: `File` (запись, чтение, удаление, права `0600`, отказ при правах шире, ключ с запрещёнными символами); `Keychain` с поддельной программой `security` (ключ приходит в stdin, а не в аргументах; код 44 — нет ключа; ошибка без ключа в тексте)
- [x] 2.2 `secrets`: `Store`, `File`, `Keychain`, проверка ключа

## 3. Клиент (`native`)

- [x] 3.1 Тесты `native` на `httptest`: заголовки `anthropic` с ключом и без, `api.anthropic.com` только с `x-api-key`; перевод истории в формат `openai` (система, текст, `tool_use` и `tool_result`, рассуждения отброшены); разбор потока `openai` (текст, рассуждения, вызовы кусками, `finish_reason`, `usage` с кэшем, `[DONE]`, обрыв до `finish_reason`, ошибка в потоке, отказ Gemini массивом); `ListModels` в обоих форматах
- [x] 3.2 `native`: `StreamRequest.Format` и `APIKey`, заголовки, `openai.go` (запрос и поток), `ListModels`

## 4. Чат (`chat`)

- [x] 4.1 Тесты `chat`: «Диалог с моделью в формате OpenAI» (ход с `read_file` на поддельном сервере, история в блоках Anthropic), «Ключ только своему адресу», «Ключа нет» (список и ход), «Свой сервер без ключа», «Токены и платные ходы», сжатие профилем `api` (ключ и формат в запросе сводки), окно из профиля без опроса сервера
- [x] 4.2 `chat`: `Options.Keys`, ветка `api` в `Service.model` и `Service.Models`, `Format` и `APIKey` в запросах хода и сжатия, `window`, `tooLong`

## 5. Приложение (`gui`)

- [x] 5.1 Тесты `gui/internal/app`: `APIServices`, `SetAPIKey`/`HasAPIKey`/`DeleteAPIKey` на `secrets.File` (ключ не возвращается ни одним методом), `ServiceModels` с ключом из хранилища, `Check` профиля `api`; сборка хранилища в `app.Open`
- [x] 5.2 `gui/internal/app`: хранилище в `Open`, методы `SettingsAPI`; привязки Wails
- [x] 5.3 Тесты фронтенда: форма «New API model» (сервис из списка — адрес, формат и семейство; ключ уходит в `SetAPIKey`, а не в правки YAML; «Key saved» и «Remove key»; «Other» с адресом, форматом и флажком своего сервера; «Ask the service»)
- [x] 5.4 `ProfilesSection.tsx`: форма профиля API, подпись вида в списке

## 6. Документация и проверка

- [x] 6.1 README: профиль `kind: api`, `format`, ключи, сервисы
- [ ] 6.2 Гейт проекта (`go build/vet/test -race`, `scripts/check-gui.sh`, `openspec validate --strict`); живая проверка: диалог через `chat.Service` с профилем `api` в формате `openai` на бесплатном стенде (`/v1/chat/completions`) и в формате `anthropic` с ключом на поддельном сервере
