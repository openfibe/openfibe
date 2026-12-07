## MODIFIED Requirements

### Requirement: Shell-вставки в теле скилла
Вставка `` !`команда` `` в теле скилла SHALL по умолчанию не исполняться: она заменяется строкой `[shell execution disabled by policy]`, а в `skill_warnings` пишется имя скилла. Выбираемый скилл глобального корня (`~/.claude/skills`), названный в `skills.allow_shell`, SHALL исполнять свои вставки при рендеринге и подставлять `stdout` без хвостовых переводов строк. Скилл из корней репозитория SHALL получать заглушку, даже если его имя есть в `skills.allow_shell`.

#### Scenario: Вставка без разрешения
- **WHEN** тело выбранного скилла `net` содержит `` !`curl example.com` ``, а `allow_shell` пуст
- **THEN** команда MUST NOT исполняться, текст задачи MUST содержать `[shell execution disabled by policy]`, а `skill_warnings` MUST называть `net`

#### Scenario: Разрешённая вставка
- **WHEN** глобальный скилл `ver` из `allow_shell` содержит `` !`echo 42` ``
- **THEN** текст задачи MUST содержать `42` на месте вставки

#### Scenario: Скилл репозитория в allow_shell
- **WHEN** `allow_shell` содержит `ver`, в `~/.claude/skills` скилла `ver` нет, а `<repo>/.agents/skills/ver/SKILL.md` содержит `` !`echo 42` ``
- **THEN** команда MUST NOT исполняться, текст задачи MUST содержать `[shell execution disabled by policy]`, а `fibe skills` MUST показать `ver` без разрешения shell и назвать `ver` в `unknown_allow_shell`

### Requirement: Команда fibe skills
`fibe skills [--repo <каталог>] [--json]` SHALL перечислять выбираемые скиллы (имя, корень, путь, `triggers`, `paths`, разрешён ли shell, число вставок), отдельно — перекрытые, проблемы разбора и имена из `allow_shell` без выбираемого скилла глобального корня. При `--json` SHALL печататься объект с полями `skills`, `shadowed`, `problems`, `unknown_allow_shell` (пустые — `[]`).

#### Scenario: Пустой список
- **WHEN** `fibe skills --json` выполнен без единого скилла во всех корнях
- **THEN** вывод MUST быть объектом, где `skills`, `shadowed`, `problems` и `unknown_allow_shell` равны `[]`, код выхода `0`
