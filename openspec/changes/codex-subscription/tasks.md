# Tasks

Тест из сценария пишется первым. Проверка корневого модуля — `go build ./... && go vet ./... && go test -count=1 ./...`, модуля `gui/` — `scripts/check-gui.sh`. Программу `codex` в тестах заменяет заглушка: сам тестовый бинарник, который печатает заданные события и зовёт MCP-сервер. Сети, GPU и входа в ChatGPT тесты не требуют.

## 1. Проверка фактов и профиль

- [x] 1.1 Живая проверка фактов из `proposal.md` на установленном `codex` с входом владельца и его согласия на расход подписки: `exec` с MCP-сервером и выключенным терминалом; отказ `apply_patch`; `callId` в вызове; строгая схема; `login status`; `config/read`, `thread/start`, `thread/resume`, `model/list` у `app-server`; конфиг пользователя не изменился. Проверка: версия и итог по каждому факту записаны в `proposal.md`, потоки без личных данных сохранены как `testdata`, расхождения внесены в спеку
- [x] 1.2 Тесты и код `config`: вид `codex_sub`, семейство `gpt` по умолчанию, полоса, отказы на `base_url`, `format`, `executor`, `web_search: true`, признак картинок. Проверка: `go test ./internal/core/config` со сценариями «Профиль подписки ChatGPT» и `stand-profiles`
- [x] 1.3 Тесты и код `codex.Status`: вход ChatGPT, вход по ключу (части ключа нет в тексте), нет входа, незнакомый ответ, нет программы; окружение без ключей API. Проверка: `go test ./internal/core/codex`
- [x] 1.4 Тесты и код `codex.Find`: сценарии «Где искать codex», команда входа с полным путём в причине отказа. Проверка: `go test ./internal/core/codex`

## 2. Рой на `codex exec`

- [x] 2.1 Тесты и код номера вызова в `mcpserve`: `claudecode/toolUseId`, без него `callId`. Проверка: `go test ./internal/core/mcpserve`
- [x] 2.2 Тесты и код `strictSchema` на схемах судьи, ревьюера и планировщика; разбор `null`. Проверка: `go test ./internal/core/codex ./internal/core/review`
- [x] 2.3 Тесты и код запуска `codex.Executor`: аргументы и окружение по design §2, токена нет в аргументах, `forced_login_method` нет нигде, задание в stdin. Проверка: `go test ./internal/core/codex`
- [x] 2.4 Тесты и код инструментов роли: «Файл секретов», «Роль только чтения», «Имя инструмента вне списка», «Песочница прогона» на заглушке среды, очередь команд. Проверка: `go test ./internal/core/codex`
- [x] 2.5 Тесты и код итога: успех, «Лимит подписки у судьи», «Повтор после обрыва связи», «Процесс упал», срок, отмена, поздний вызов после снятия, снятие при `command_execution` и `file_change` в потоке. Проверка: `go test -race ./internal/core/codex`
- [x] 2.6 Тесты и код ветки `Dispatch.Codex` и сборки в `run.DefaultExecutor`; прогон `--balanced` с судьёй `codex_sub` и прогон `--quality` с платным кандидатом `codex_sub` на заглушке. Проверка: `go test ./internal/core/executor ./internal/core/run`

## 3. Судья и планировщик режима

- [x] 3.1 Тесты и код `judge` и `planner` в `config`: сценарии `run-modes`, порядок ошибок, режим без новых ключей даёт прежний JSON. Проверка: `go test ./internal/core/config`
- [x] 3.2 Тесты и код `run`: «GPT судит, Claude пишет», «Планировщик у cheap», судья `repair`, `fibe select`, «Судья другого семейства, чем платный кандидат»; параметры видны в `report.json` и `bench compare`. Проверка: `go test ./internal/core/run ./internal/core/bench`
- [x] 3.3 Тесты и код `doctor`: «Все платные роли на ChatGPT», «Назначен codex без входа», «codex не назначен», прежние сценарии `claude` без изменений. Проверка: `go test ./internal/core/run ./cmd/fibe`
- [x] 3.4 README, `docs/reference.md`, `examples/`: профиль `codex_sub`, вход, `judge` и `planner`, проверенная версия, личный `AGENTS.md`, рекомендация OpenAI об автоматизации, прежние версии `fibe`. Проверка: `go test` примеров зелёный

## 4. Диалог на `codex app-server`

- [x] 4.1 Вынести из `chat/claude.go` общую часть по design §7 без смены поведения. Проверка: `go test -race ./internal/core/chat` зелёный, файлы `claude_*_test.go` не изменены
- [x] 4.2 Тесты и код клиента `app-server`: запросы и ответы, уведомления, отказ на запрос сервера, незнакомое уведомление, обрыв процесса. Проверка: `go test -race ./internal/core/codex`
- [x] 4.3 Тесты и код начала сессии: «MCP-сервер пользователя в диалоге», «Список серверов не получен», вход по `account/read`. Проверка: `go test ./internal/core/codex`
- [x] 4.4 Тесты и код хода: текст по мере появления, «Вызов инструмента», «Вопрос пользователю», карточка роя, «Лимит подписки», «Предел шагов», «Остановка хода диалога», «Окно от codex», учёт платных ходов. Проверка: `go test -race ./internal/core/chat`
- [x] 4.5 Тесты и код продолжения: «Второй ход», «Смена модели» в обе стороны, «Сессия удалена», откат, «Сжатие диалога». Проверка: `go test ./internal/core/chat`
- [x] 4.6 Тесты и код картинок сообщения и результата инструмента, удаление временных файлов; выбор модели и «codex не установлен». Проверка: `go test ./internal/core/chat`

## 5. Приложение

- [x] 5.1 Тесты и код `codex.Models` и проверки профиля в `stand` и `gui/internal/app`: скрытые модели, почты и токенов нет в ответе, без обращения к модели; привязки Wails. Проверка: `go test ./internal/core/codex ./internal/core/stand`, `scripts/check-gui.sh`
- [x] 5.2 Тесты и код формы «Add ChatGPT model» и назначения первой платной модели. Проверка: `scripts/check-gui.sh` со сценариями «Форма модели ChatGPT»
- [x] 5.3 Тесты и код экрана режимов: судья, планировщик, подпись о ролях платной модели, отказ удалить занятый профиль. Проверка: `scripts/check-gui.sh`
- [x] 5.4 Тесты и код экрана окружения: `codex` при профиле `codex_sub`, «Профилей ChatGPT нет». Проверка: `scripts/check-gui.sh`

## 6. Сквозная проверка

- [ ] 6.1 Полный гейт: корневой модуль с `-race`, `scripts/check-gui.sh`, `openspec validate codex-subscription --strict`
- [ ] 6.2 Живая проверка с входом владельца и его согласия на расход подписки: `fibe do --quality` на учебном репозитории с `paid: opus`, `judge` и `planner` на `codex_sub`; то же с `codex_sub` в `paid`; ревьюер `codex_sub`; диалог с правкой файла, вопросом, картинкой, остановкой и вторым ходом. Проверка: отчёты и состояния хода записаны в этом файле, `~/.codex/config.toml` не изменился

## Workflow follow-up

- Ревью двумя моделями по скиллу `review`, затем архив change'а.
