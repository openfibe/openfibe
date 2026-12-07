## 1. Тесты (RED)

- [x] 1.1 `native/tools`: описания и порядок инструментов; неизвестный инструмент; некорректный вход
- [x] 1.2 `native/tools`: пути — `..`, абсолютный вне корня, ссылка наружу на чтение и запись, `.git`, запись через ссылку
- [x] 1.3 `native/tools`: `read_file` с диапазоном; `write_file` в новый каталог
- [x] 1.4 `native/tools`: `edit_file` — точная, `replace_all`, неоднозначная, нечёткая по отступам, не найден
- [x] 1.5 `native/tools`: `grep` (сортировка, `.git`, двоичный файл, `path`, `glob`), `glob` с `**`
- [x] 1.6 `native/tools`: `terminal` — разрешённая команда, запрещённые команды, композиция, опасные флаги, срок
- [x] 1.7 `native/tools`: режим `readonly`; `attempt_completion`; обрезка вывода по UTF-8
- [x] 1.8 `native/tools`: файлы секретов в `read_file`, `grep`, `glob`

## 2. Реализация (GREEN)

- [x] 2.1 Пакет `internal/core/native/tools`: `Spec`, `Result`, `Options`, `New`, `Specs`, `Exec`, `truncate`
- [x] 2.2 Разрешение пути и правила записи
- [x] 2.3 `read_file`, `write_file`, `edit_file`
- [x] 2.4 `grep`, `glob`
- [x] 2.5 `terminal` и белые списки режимов; `attempt_completion`; файлы секретов
- [x] 2.6 Дизайн §5.10: строка о разбиении v1b на change'и; запись в `DECISIONS.md`
- [x] 2.7 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные

## 3. Правки по ревью d5a3ba2 (fix1)

- [x] 3.1 `resolve`: запрет записи в `.git` по разрешённому пути, любой компонент, без учёта регистра; абсолютный путь — в любой форме корня (design §2)
- [x] 3.2 `read_file`/`edit_file` — только обычные файлы, `grep` пропускает необычные; `write_file` без `content` — ошибка (design §10–§11)
- [x] 3.3 `terminal` без шелла: отказ на `'`, `"`, `\`, `$`; запуск argv; ошибка `запуск`; `rg --hostname-bin` (design §5)
- [x] 3.4 `isSecret` без учёта регистра (design §8)
- [x] 3.5 По ревью `47beb35` (Minor «чинить»): `edit_file` без `new_string` — ошибка; `edit_file` отказывает для файлов секретов
