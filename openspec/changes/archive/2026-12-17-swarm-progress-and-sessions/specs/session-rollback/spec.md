# Spec Delta

## ADDED Requirements

### Requirement: Правка в worktree исполнителя
Вложенный репозиторий, у которого `.git` — файл (связанный git worktree, например `.claude/worktrees/agent-<id>`), SHALL считаться worktree исполнителя. Правка в нём инструментом диалога SHALL NOT давать строку «cannot be reverted». Вместо неё за ход SHALL показываться одна строка на каждый такой worktree: `<корень worktree> is an executor's own git worktree: the chat does not track or revert changes there`. Для вложенного репозитория с каталогом `.git` предупреждение SHALL оставаться прежним.

#### Scenario: Несколько правок в одном worktree
- **WHEN** за ход инструмент правки трижды изменил разные файлы в `.claude/worktrees/agent-1/`
- **THEN** в диалоге MUST быть одна строка о worktree и MUST NOT быть строк «cannot be reverted»

#### Scenario: Настоящий вложенный репозиторий
- **WHEN** инструмент правки изменил файл в `sub/`, где лежит каталог `sub/.git`
- **THEN** пользователь MUST увидеть, что эту правку из диалога не откатить
