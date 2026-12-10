# Design: no-writes-outside

## §1 Запись внутри каталога

`writeInside(dir, rel string, data []byte) error` в `internal/core/gitx/gitx.go`:

1. `os.OpenRoot(dir)`, при выходе `Close`;
2. `root.MkdirAll(filepath.Dir(rel), 0o755)`;
3. `root.WriteFile(rel, data, 0o644)`.

`rel` — путь от `dir` в записи системы. `os.Root` раскрывает ссылки сам и отказывает, если путь ведёт наружу, в том числе по абсолютной ссылке. Ошибка оборачивается через `%w`, имя файла добавляет вызывающий.

Её зовут вместо пары `os.MkdirAll` и `os.WriteFile` три места: `PrepareFrozenBase` (`wtDir`), `CommitFiles` (`wtDir`), `TaskSnapshot` (`dstDir`). Проверки путей до записи и `addPaths` остаются: первые дают понятный текст, вторая раскрывает ссылку внутрь копии для индекса.

## §2 Каталог `probes/`

`saveProbeFiles`: `os.RemoveAll(root)` вернул ошибку — выход без записи.

## §3 Окружение

`GIT_REFERENCE_BACKEND` — в `repoGitEnv` (`cmd/fibe/git_env.go`), в комментарии — в числе добавленных к списку git.
