# Design: cli-git-diff-output

## §1. Списки инструментов

В `buildInvocation` (`internal/core/executor/executor.go`) из `--allowedTools` убирается `Bash(git diff*)` в трёх местах: режим только чтения, пишущие режимы без песочницы, пишущие режимы с песочницей. Порядок остальных элементов не меняется. В `--disallowedTools` правил о `git diff` нет. Над `switch req.Mode` — комментарий, почему правила нет.

## §2. Проверка поведения `claude`

Вживую, `claude` 2.1.322, `--bare`, локальная модель, каталог настроек пустой, без `Bash(git diff*)` в разрешённых. Итог одинаков в пишущем режиме (`acceptEdits`) и в режиме только чтения.

| команда | итог |
|---|---|
| `git diff`, `git diff --stat HEAD`, `git diff HEAD -- a.txt` | выполнены |
| `git diff --output=../../x` | отказ |
| `git diff --name-only --line-prefix=zz --output ../../x` | отказ |
| `git diff "--out"put=../../x` | отказ |

В набор тестов это не входит: тесты идут без `claude` и без сети.

## §3. Тесты

`internal/core/executor/cli_git_diff_test.go` проверяет аргументы `buildInvocation` для трёх режимов, с песочницей и без неё. `cli_secret_deny_test.go` держит списки дословно, поэтому его ожидания правятся вместе с поведением.
