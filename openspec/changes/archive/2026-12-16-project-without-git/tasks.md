# Tasks

## 1. Ядро

- [x] 1.1 `gitx.Installed`, `gitx.StateOf`, отказ `gitx.Run` без git — `go test ./internal/core/gitx`
- [x] 1.2 `files` и подсказка `@` вне git — `go test ./internal/core/files ./internal/core/chat`
- [x] 1.3 Границы снимка вне репозитория — `go test ./internal/core/snapshot`
- [x] 1.4 Доверие к конфигу вне git — `go test ./internal/core/run`
- [x] 1.5 `SwarmState.Needs`, `SwarmBase`, `CreateSwarmBase` — `go test ./internal/core/chat`

## 2. Приложение

- [x] 2.1 Открытие любой папки, экран окружения, установка git, привязки — `go test ./...` в `gui/`
- [x] 2.2 `ProjectBar` без вопроса, окно репозитория у роя, полоса о git — `vitest`
- [ ] 2.3 README: абзац о папке вне git — после незакоммиченной переработки README в основном чекауте (текст — `2600be0:README.md`, «Desktop app»)

## 3. Проверка целиком

- [x] 3.1 Гейт корня, `scripts/check-gui.sh`, `openspec validate project-without-git --strict`
- [ ] 3.2 Живая проверка собранного приложения: папка вне git, репозиторий без коммитов, запуск без git
