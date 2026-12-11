# Design: release-binaries

## 1. `fibe version`

`cmd/fibe/version.go`: `cmdVersion(args []string, stdout, stderr io.Writer) int`, вызывается для `version` и `--version`. Печатает одну строку в stdout: `fibe <версия> <GOOS>/<GOARCH> <версия Go>`, код `0`. Версия — `debug.ReadBuildInfo().Main.Version`; пустая (нет сведений сборки) — `(devel)`. Лишний аргумент — сообщение в stderr и код `2`. Строка есть в справке.

## 2. `scripts/build-release.sh <версия> <каталог>`

1. Версия — `vX.Y.Z` с необязательным `-суффиксом`, иначе отказ.
2. Для каждой цели из `darwin/amd64 darwin/arm64 linux/amd64 linux/arm64`: `CGO_ENABLED=0 go build -trimpath -ldflags "-s -w"`.
3. Версия внутри бинарника (`go version -m`, строка `mod`) обязана совпасть с заданной. Так ловятся сборка не с тега и изменённое дерево (`+dirty`).
4. Архив `fibe_<X.Y.Z>_<os>_<arch>.tar.gz` с каталогом того же имени: `fibe`, `README.md`, `LICENSE`, `NOTICE`, `THIRD_PARTY_NOTICES.md`, `third_party/licenses/`, `examples/`.
5. `checksums.txt` — SHA-256 всех архивов в формате `sha256sum`.

Непустой каталог назначения — отказ: старый архив не должен попасть в выпуск.

## 3. `.github/workflows/release.yml`

Запуск — отправка тега `v*`.

| Задание | Машина | Что |
|---|---|---|
| `build` | `ubuntu-latest` | клон с историей и тегами, Go из `go.mod`, скрипт, архивы в артефакт |
| `smoke` | `ubuntu-latest`, `ubuntu-24.04-arm`, `macos-latest`, `macos-15-intel` | контрольная сумма, распаковка, `fibe version` называет тег и свою платформу, `fibe report` открывает журнал |
| `publish` | `ubuntu-latest` | `gh release create` с архивами, `checksums.txt` и текстом из сообщения тега |

`publish` зависит от всех `smoke`: один сбой — выпуска нет. `permissions: contents: read` у файла, `contents: write` — только у `publish`. Тег с дефисом (`v0.2.0-rc1`) публикуется как предварительный.

`fibe report` в проверке — самый дешёвый способ пройти через SQLite без cgo на настоящей платформе; журнал — временный, через `FIBE_JOURNAL`.

`actions/checkout` кладёт аннотированный тег как лёгкий, поэтому сообщение тега читается после `git fetch --force origin refs/tags/<тег>:refs/tags/<тег>`.
