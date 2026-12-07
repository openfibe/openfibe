## ADDED Requirements

### Requirement: Каталог скиллов для кандидатов роя
Ядро (`fibe run` и `fibe do`) SHALL передавать в запрос каждого кандидата роя (`implement`, в том числе repair и эскалации) каталог `ExecRequest.Skills` из всех найденных (выбираемых) скиллов прогона, кроме внедрённых в текст задачи, по возрастанию имени; скилл, пропущенный из блока задачи по лимиту объёма, в каталог входит. Без корней поиска скиллов каталог SHALL быть пустым.

#### Scenario: Каталог без внедрённого скилла
- **WHEN** в корне скиллов есть `go-style` и `net`, а прогон запущен с `--skill go-style`
- **THEN** каждый запрос кандидата с режимом `implement` MUST содержать в `Skills` ровно `net`

#### Scenario: Скилл, пропущенный по лимиту
- **WHEN** прогон запущен с `--skill huge`, а тело `huge` больше 32 КиБ
- **THEN** каталог кандидата MUST содержать `huge`

#### Scenario: Каталог в fibe do
- **WHEN** `fibe do` запущен с `--skill go-style`, а в корне скиллов есть `go-style` и `net`
- **THEN** каждый запрос кандидата с режимом `implement` MUST содержать в `Skills` ровно `net`

#### Scenario: Каталог в repair
- **WHEN** в корне скиллов есть `net`, а судья отбраковал всех зелёных кандидатов и прогон перешёл к repair
- **THEN** запрос repair MUST содержать в `Skills` ровно `net`

#### Scenario: Без корней поиска
- **WHEN** прогон запущен без корней поиска скиллов
- **THEN** ни один запрос MUST NOT содержать `Skills`, а элементы кандидатов в `report.json` MUST NOT содержать `skills_invoked`

#### Scenario: Вставка в теле каталога
- **WHEN** глобальный скилл `ver` из `allow_shell` с телом `` !`echo 42` `` не внедрён в задачу
- **THEN** тело `ver` в каталоге кандидата MUST содержать `[shell execution disabled by policy]` и MUST NOT содержать `42`

### Requirement: Элементы каталога
Элемент каталога SHALL содержать имя, описание из frontmatter и тело `skills.StubBody`: shell-вставки заменены заглушкой `[shell execution disabled by policy]` независимо от `skills.allow_shell`.

#### Scenario: Описание в каталоге
- **WHEN** у скилла `net` в frontmatter описание `тест`
- **THEN** элемент `net` каталога MUST иметь описание `тест`

### Requirement: Тело скилла с заглушками
`skills.StubBody(Skill)` SHALL возвращать тело скилла, в котором каждая shell-вставка вне огороженных блоков заменена заглушкой, а вставки внутри блоков оставлены как есть; команды SHALL NOT исполняться.

#### Scenario: Разрешённый скилл без исполнения
- **WHEN** скилл с `ShellAllowed` и телом из строки `` a !`echo hi` b `` и огороженного ` ``` ` блока со строкой `` !`date` `` передан в `StubBody`
- **THEN** первая строка MUST стать `a [shell execution disabled by policy] b`, а строка `` !`date` `` в блоке MUST остаться как есть

### Requirement: Загруженные скиллы в отчёте
Элемент кандидата в `report.json` SHALL содержать `skills_invoked` — имена скиллов, загруженных агентом через `invoke_skill`; без вызовов поле SHALL отсутствовать.

#### Scenario: Кандидат загрузил скилл
- **WHEN** исполнитель кандидата вернул `SkillsInvoked: ["net"]`
- **THEN** элемент этого кандидата в `report.json` MUST содержать `"skills_invoked": ["net"]`
