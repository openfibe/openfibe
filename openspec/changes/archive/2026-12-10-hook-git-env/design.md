# Design: hook-git-env

`cmd/fibe/git_env.go`: список `repoGitEnv` и функция `dropRepoGitEnv()`, которая вызывает `os.Unsetenv` для каждого имени. `main()` вызывает её первой строкой, до разбора аргументов.

Список: `GIT_ALTERNATE_OBJECT_DIRECTORIES`, `GIT_COMMON_DIR`, `GIT_CONFIG`, `GIT_DIR`, `GIT_GRAFT_FILE`, `GIT_IMPLICIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_NAMESPACE`, `GIT_NO_REPLACE_OBJECTS`, `GIT_OBJECT_DIRECTORY`, `GIT_PREFIX`, `GIT_QUARANTINE_PATH`, `GIT_REPLACE_REF_BASE`, `GIT_SHALLOW_FILE`, `GIT_WORK_TREE`.

Это `git rev-parse --local-env-vars` git 2.54 без `GIT_CONFIG_PARAMETERS` и `GIT_CONFIG_COUNT`, с добавленными `GIT_NAMESPACE` и `GIT_QUARANTINE_PATH`. Тест берёт имена у установленного git и проверяет, что гейт их не получил: новая переменная в новой версии git сделает его красным.

`GIT_DIR` и `GIT_WORK_TREE`, которые `Workspace.git` передаёт командам рабочей копии, не затронуты: они добавляются к окружению дочернего процесса, а не процесса `fibe`.

Отдельного теста на git самого `fibe` нет: он получает то же окружение процесса, что и гейт.

Проверка идёт через настоящий `main()`: тестовый двоичный файл запускает сам себя с командой `doctor --cheap --gate …`.
