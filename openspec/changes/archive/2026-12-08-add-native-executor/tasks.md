## 1. Профиль и маршрутизация

- [x] 1.1 `config.Profile.Executor`, константы `ExecutorCLI`/`ExecutorNative`, проверка в `readLayer` (design §11)
- [x] 1.2 `executor.Dispatch` (design §10)

## 2. Цикл

- [x] 2.1 Пакет `internal/core/native`: `Options`, `New`, проверка запроса до сети (design §1–§2)
- [x] 2.2 HTTP-клиент `/v1/messages`: тело, заголовки, повторы, лимит чтения (design §3, §7)
- [x] 2.3 Ход цикла: исполнение `tool_use`, `attempt_completion`, ответ без инструментов, `max_tokens`, лимит ходов, учёт токенов (design §4–§5, §8)
- [x] 2.4 `structured_output`: инструмент по схеме, проверка `required`, напоминание (design §5–§6)
- [x] 2.5 Срок и отмена (design §9)
- [x] 2.6 Транскрипт в `RawOutput` (design §8)

## 3. Сборка

- [x] 3.1 `run.NewEngine(nil, …)` собирает `Dispatch` (design §12)
- [x] 3.2 `2026-12-03-openfibe-design.md` §5.10: строка о `executor: native` в профиле

## 4. Правки по ревью 8b38489

- [x] 4.1 `cN.raw.json` — права `0600` (транскрипт с выводом инструментов); опечатка в системном промпте
