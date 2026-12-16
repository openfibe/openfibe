# Design

## 1. Ядро: `internal/core/gitx/init.go`

- `CanInit(ctx, dir) (bool, error)` — `true`, только если в `dir` нет записи `.git` и `git rev-parse --git-dir` отказал словами `not a git repository (or any …` (`LC_ALL=C`). По одному коду 128 судить нельзя: с ним же git отвечает на чужого владельца и повреждённый `.git`, и `git init` там испортил бы чужое. «Голый» репозиторий узнаётся вызовом с `-c safe.bareRepository=all`. Если текст git изменится, приложение вернётся к отказу.
- `Init(ctx, dir) error` — ещё раз проверяет `CanInit` (между вопросом и ответом каталог мог измениться), затем `git init -q` и `git commit --allow-empty`. Индекс нового репозитория пуст, файлы папки в коммит не попадают.
- Оба вызова снимают переменные окружения, задающие другой репозиторий (`GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE` и остальные из `git rev-parse --local-env-vars`, кроме настроек `GIT_CONFIG*`): с `GIT_DIR` команда `git init` создала бы репозиторий в другом месте.
- Имя ветки — по настройкам git пользователя (`init.defaultBranch`).
- Сбой коммита после `git init`: ошибка с ответом git, `.git` остаётся. Удалять каталог программа не берётся; повторное открытие папки сработает.

## 2. Приложение

- `AppAPI.CanCreateRepository(dir) bool` и `AppAPI.CreateRepository(dir) Project`; второй создаёт и открывает. `OpenProject` не меняется: отказ и «ничего не создаёт» остаются за ним.
- `ProjectBar`: после отказа `OpenProject` зовёт `CanCreateRepository`. `true` — вопрос (`alertdialog`) с полным путём, кнопки «Create repository» и «Cancel»; иначе — причина отказа. Пока репозиторий создаётся, кнопки выключены. Ошибка создания — в полосе, вопрос закрывается.
