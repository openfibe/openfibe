## ADDED Requirements

### Requirement: Git инструмента terminal не включает программы диффа
`terminal` SHALL отклонять (`команда не разрешена`) у `git` слова с префиксом `--ext-diff` и `--textconv`, с песочницей и без неё: последний флаг у git побеждает, и они вернули бы внешний дифф и textconv из настроек пользователя.

#### Scenario: Агент просит внешний дифф
- **WHEN** настройки git пользователя задают `./run.sh` из рабочей копии как `diff.external`, `diff.<драйвер>.command` или `textconv`, и в режиме песочницы вызваны `git diff --ext-diff`, `git diff --textconv`, `git log -p --ext-diff`, `git show --ext-diff HEAD` и `git show HEAD --textconv`
- **THEN** каждый результат MUST иметь признак ошибки с текстом `команда не разрешена`, а `run.sh` MUST NOT исполниться

#### Scenario: Похожие флаги
- **WHEN** вызваны `git diff --no-ext-diff`, `git diff --no-textconv` и `git diff --text`
- **THEN** каждый результат MUST NOT иметь признака ошибки
