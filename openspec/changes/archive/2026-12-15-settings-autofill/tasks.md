# Tasks

Тест из сценария пишется первым. Проверка корневого модуля — `go build ./... && go vet ./... && go test -count=1 ./...`, модуля `gui/` — `scripts/check-gui.sh`.

## 1. Ядро

- [x] 1.1 Тесты и код `sandbox.Images` и `sandbox.Suggest`: «Образ уже скачан», «Подходящего образа нет», образ с реестром, `<none>`. Проверка: `go test ./internal/core/sandbox`
- [x] 1.2 Тесты и код `SettingsAPI`: `ServerModels` с семейством и окном, `SandboxOptions` («Нет программы контейнеров», «Установлен только Podman»), `GateCheck`, `GateTimeoutMin`; привязки Wails. Проверка: `scripts/check-gui.sh`

## 2. Экран

- [x] 2.1 Тесты и код формы локальной модели: сценарии «Шаги форм локальной модели и Claude». Проверка: `scripts/check-gui.sh`
- [x] 2.2 Тесты и код формы Claude и профиля `cli_template`. Проверка: `scripts/check-gui.sh`
- [x] 2.3 Тесты и код «Модели по умолчанию назначаются сами». Проверка: `scripts/check-gui.sh`
- [x] 2.4 Тесты и код «Подбор песочницы» в разделах «Swarm runs» и «Permissions». Проверка: `scripts/check-gui.sh`
- [x] 2.5 Тесты и код «Гейт не задан» и «Набор инструментов без вопроса». Проверка: `scripts/check-gui.sh`
- [x] 2.6 README: добавление локальной модели и Claude, подбор образа. Проверка: названия кнопок совпадают с формой

## 3. Сквозная проверка

- [x] 3.1 Полный гейт: корневой модуль с `-race`, `scripts/check-gui.sh`, `openspec validate settings-autofill --strict`
- [x] 3.2 Снимки форм на собранном интерфейсе: лишних полей нет

## Workflow follow-up

- Ревью двумя моделями по скиллу `review`, затем архив change'а после `advisory-reviewers` и `opencode-go`.
