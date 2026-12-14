## 1. Песочница

- [x] 1.1 Тесты сначала: `TestSbxRunArgs` — среди `--tmpfs` есть `/tmp:rw,exec,mode=1777`; `TestReadOnlyArgs` — `--tmpfs` ровно два: кэш сборки и `/tmp`
- [x] 1.2 `runArgs`: `--tmpfs /tmp:rw,exec,mode=1777` для любого контейнера песочницы
- [x] 1.3 Гейт: `go build ./... && go vet ./... && go test -count=1 ./...`, `openspec validate sandbox-tmp-in-memory --strict`
