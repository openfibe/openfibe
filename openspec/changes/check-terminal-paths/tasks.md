# Tasks

## 1. Проверка аргументов терминала

- [x] 1.1 `Set.checkTerminalArgs`: граница путей для слов и значений флагов, пути записи у `gofmt` (design §1)
- [x] 1.2 Секреты в словах: имя слова, имя цели ссылки, часть после `:` (design §1)
- [x] 1.3 Исключения файлов секретов для `grep` и `rg` (design §2)
- [x] 1.4 Флаги перехода по ссылкам у `grep` и `rg` в `hasDangerousFlags` (design §3)
- [x] 1.5 Описание инструмента `terminal` для модели (design §4)
- [x] 1.6 Замороженные тесты зелёные: `internal/core/native/tools/terminal_paths_test.go`, `internal/core/native/tools/sandbox_tools_test.go`

## 1б. Круг правок по ревью `f6962ed`

- [x] 1.7 Значение флага проверяется на секрет, кроме флагов исключения (design §1)
- [x] 1.8 `searchArgs`: исключения после аргументов модели и перед `--`, `rg --no-config` (design §2)
- [x] 1.9 Запуск на машине без `POSIXLY_CORRECT` (design §2)
- [x] 1.10 `git --no-index` в `hasDangerousFlags` (design §3)

## 1в. Круг правок по приёмке `d00fe6f`

- [x] 1.11 `searchArgs`: первое исключение вставляется дважды (design §2)
- [x] 1.12 `grep`: запрет сокращений `--dereference-recursive` (design §3)

## 1г. Круг правок по ревью `1c907fc`

- [x] 1.13 Слова на `-` проверяются как пути, компонент `..` отклоняется, имя самого слова — секрет (design §1)
- [x] 1.14 Запуск на машине без `GREP_OPTIONS` (design §2)

## 2. Документы

- [ ] 2.1 README (модель безопасности и раздел о песочнице: что `terminal` теперь проверяет и что нет), `DECISIONS.md` D-046
