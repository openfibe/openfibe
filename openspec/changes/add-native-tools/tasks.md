## 1. Тесты (RED)

- [ ] 1.1 `native/tools`: описания и порядок инструментов; неизвестный инструмент; некорректный вход
- [ ] 1.2 `native/tools`: пути — `..`, абсолютный вне корня, ссылка наружу на чтение и запись, `.git`, запись через ссылку
- [ ] 1.3 `native/tools`: `read_file` с диапазоном; `write_file` в новый каталог
- [ ] 1.4 `native/tools`: `edit_file` — точная, `replace_all`, неоднозначная, нечёткая по отступам, не найден
- [ ] 1.5 `native/tools`: `grep` (сортировка, `.git`, двоичный файл, `path`, `glob`), `glob` с `**`
- [ ] 1.6 `native/tools`: `terminal` — разрешённая команда, запрещённые команды, композиция, опасные флаги, срок
- [ ] 1.7 `native/tools`: режим `readonly`; `attempt_completion`; обрезка вывода по UTF-8
- [ ] 1.8 `native/tools`: файлы секретов в `read_file`, `grep`, `glob`

## 2. Реализация (GREEN)

- [ ] 2.1 Пакет `internal/core/native/tools`: `Spec`, `Result`, `Options`, `New`, `Specs`, `Exec`, `truncate`
- [ ] 2.2 Разрешение пути и правила записи
- [ ] 2.3 `read_file`, `write_file`, `edit_file`
- [ ] 2.4 `grep`, `glob`
- [ ] 2.5 `terminal` и белые списки режимов; `attempt_completion`; файлы секретов
- [ ] 2.6 Дизайн §5.10: строка о разбиении v1b на change'и; запись в `DECISIONS.md`
- [ ] 2.7 `go build ./... && go vet ./... && go test -count=1 ./...` зелёные
