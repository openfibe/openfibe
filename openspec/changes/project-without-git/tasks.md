# Tasks

## 1. Ядро

- [ ] 1.1 `gitx.Installed`, `gitx.StateOf`, отказ `gitx.Run` без git — `go test ./internal/core/gitx`
- [ ] 1.2 `files` и подсказка `@` вне git — `go test ./internal/core/files ./internal/core/chat`
- [ ] 1.3 Границы снимка вне репозитория — `go test ./internal/core/snapshot`
- [ ] 1.4 Доверие к конфигу вне git — `go test ./internal/core/run`
- [ ] 1.5 `SwarmState.Needs`, `SwarmBase`, `CreateSwarmBase` — `go test ./internal/core/chat`

## 2. Приложение

- [ ] 2.1 Открытие любой папки, экран окружения, установка git, привязки — `go test ./...` в `gui/`
- [ ] 2.2 `ProjectBar` без вопроса, окно репозитория у роя, полоса о git — `vitest`
- [ ] 2.3 README

## 3. Проверка целиком

- [ ] 3.1 Гейт корня, `scripts/check-gui.sh`, `openspec validate project-without-git --strict`
- [ ] 3.2 Живая проверка собранного приложения: папка вне git, репозиторий без коммитов, запуск без git
