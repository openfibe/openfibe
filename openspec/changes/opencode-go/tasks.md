# Tasks

Тест из сценария пишется первым. Проверка корневого модуля — `go build ./... && go vet ./... && go test -count=1 ./...`, модуля `gui/` — `scripts/check-gui.sh`. Сеть в тестах не нужна: `http.RoundTripper` подменяется.

## 1. Клиент (`native`)

- [x] 1.1 Тесты и код `isOpenCode`, `StreamRequest.Session`, `UserAgent` и заголовков в `attempt`: «Повтор после сбоя», «Другой сервис» (в том числе `opencode.ai.example.com`, `http://opencode.ai`), оба формата, пустой номер у адреса OpenCode — ошибка без запроса; «Выпущенная версия», «Сборка без версии». Проверка: `go test ./internal/core/native`
- [x] 1.2 Тесты и код номера в `Executor.Run`: «Запуск ревьюера», «Содержание номера»; запросы стенда не меняются. Проверка: `go test ./internal/core/native`
- [x] 1.3 Тесты и код `CheckKey`: «Неверный ключ», «Нет подписки», «Рабочий ключ», «Сервис недоступен», «Другой адрес OpenCode», перенаправление на чужой адрес, ключа нет в тексте ошибки. Проверка: `go test ./internal/core/native`

## 2. Диалог и сборка программ (`chat`, `run`, `cmd/fibe`)

- [x] 2.1 Тесты и код номера диалога в `turnModel.stream`: «Ходы одного диалога» (с переоткрытием базы), «Два диалога», «Сжатие диалога», «Содержание номера». Проверка: `go test ./internal/core/chat`
- [x] 2.2 Тесты и код передачи версии: `run.DefaultExecutor`, `cmd/fibe` (одна функция версии с `fibe version`). Проверка: `go test ./internal/core/run ./cmd/fibe`

## 3. Настройки (`config`, `gui`)

- [x] 3.1 Тест и код строки OpenCode Go в `config.APIServices`. Проверка: `go test ./internal/core/config`
- [x] 3.2 Тесты и код `gui/internal/app`: версия в `Core`, `CheckKey` в `ServiceModels` и `checkAPI`, «Проверка профиля OpenCode Go», «Модели нет в списке»; запрос моделей без ключа показывает список. Проверка: `scripts/check-gui.sh`
- [x] 3.3 Тесты и код `APIProfileForm`: «Добавление модели», «Семейство не вписано», «Сервис со своим семейством», «Смена сервиса». Проверка: `scripts/check-gui.sh`
- [x] 3.4 README: OpenCode Go в списке сервисов, где взять ключ, пример профиля, подсказка о семействе, модели contributor обучаются на запросах. Проверка: адрес и формат примера совпадают с `config.APIServices`, `examples_test.go` зелёный

## 5. Форма по шагам (решение 8)

- [ ] 5.1 Тесты и код `config.FamilyOf`: «Варианты одного семейства», «Модели разных поставщиков», «Неизвестная модель», пустая строка и название из одних цифр. Проверка: `go test ./internal/core/config`
- [ ] 5.2 Тесты и код `ListModels` с названием, семейством и окном: «Модели без диалога», поля окна разных сервисов, список Anthropic с `type: model`. Проверка: `go test ./internal/core/native`
- [ ] 5.3 Тесты и код `SettingsAPI.ServiceModels`, `ModelFamily`, `checkAPI`; привязки Wails. Проверка: `scripts/check-gui.sh`
- [ ] 5.4 Тесты и код `APIProfileForm`: все сценарии «Шаги формы модели по API», «Добавление модели», ответ после смены сервиса, форма правки. Проверка: `scripts/check-gui.sh`
- [ ] 5.5 README: шаги добавления модели, семейство подставляется. Проверка: названия кнопок совпадают с формой

## 4. Сквозная проверка

- [ ] 4.1 Полный гейт: корневой модуль с `-race`, `scripts/check-gui.sh`, `openspec validate opencode-go --strict`
- [ ] 4.2 Живая проверка с ключом владельца, сохранённым через приложение, и с его согласия на расход подписки. «Check» проходит; диалог на `glm-5.3`, `kimi-k3` и `deepseek-v4-pro` отвечает после двух вызовов инструментов подряд; `fibe run --balanced` на учебном репозитории с одним из них ревьюером даёт запись `done` в `report.json`. Последнее закрывает и задачу 6.2 change'а `advisory-reviewers`

## Workflow follow-up

- Ревью двумя моделями по скиллу `review`, затем архив change'а.
