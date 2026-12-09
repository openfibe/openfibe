## MODIFIED Requirements

### Requirement: Режим только чтения
В режиме `readonly` описания инструментов SHALL NOT включать `write_file` и `edit_file`, их вызов SHALL давать ошибку, а белый список `terminal` SHALL быть `ls`, `cat`, `git diff`, `git status`.

#### Scenario: Запись в режиме чтения
- **WHEN** набор создан в режиме `readonly`, и вызваны `write_file` с путём `new.txt` и `terminal` с командами `go test ./...` и `head f.txt`
- **THEN** все результаты MUST иметь признак ошибки, а файл `new.txt` MUST NOT появиться

#### Scenario: Запись флагом в кавычках
- **WHEN** набор создан в режиме `readonly`, и вызвана команда `git diff '--output=victim.txt'`
- **THEN** результат MUST иметь признак ошибки, а файл `victim.txt` MUST NOT появиться
