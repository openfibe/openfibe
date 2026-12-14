# Tasks

Проверка скриптов — запуском на Mac с Apple silicon и `shellcheck`, workflow — `actionlint`; без GPU. Сценарии, которым нужен черновик на GitHub («Черновик из другого коммита», «Выпуск уже опубликован», выкладка и публикация), проходят на следующем теге — его выпустить как `-rc`.

## 1. Сборки macOS на Mac

- [x] 1.1 `scripts/build-app.sh` собирает `darwin/amd64` на Mac с Apple silicon при `GOARCH=amd64`, проверка версии — под Rosetta 2; проверить сборкой обоих архивов macOS — оба собраны `release-mac.sh --check` на `36e121c`
- [x] 1.2 `scripts/release-mac.sh` вместо `scripts/release-mac-arm64.sh`: обе архитектуры, отказ без Rosetta 2 до выкладки, `lipo -archs` и `minos 13.0` бандла, архивы `fibe` macOS из черновика с версией, `vcs.revision` и `fibe report`, обе суммы в `checksums.txt`, публикация; `--check` — сборка и проверка обоих приложений без GitHub; проверить `--check` на текущем коммите, отказ без Rosetta 2 — с подменой `arch` в `PATH`, отказ без выкладки при сбое одной архитектуры — порядком кода (выкладка только после проверок обеих), `shellcheck` — `--check` на `36e121c`: обе архитектуры, `darwin/amd64` под Rosetta 2, 31 с; без Rosetta (подменённый `arch`) — отказ до сборки; `shellcheck` чистый
- [x] 1.3 `release.yml`: приложение и `smoke` — только Linux, `collect` ждёт 4 архива `fibe` и 2 приложения; `actionlint`; ручной запуск workflow на ветке — по слову владельца, иначе первый тег — `actionlint` чистый; ручного запуска не было, workflow проходит на следующем теге
- [x] 1.4 README: имя скрипта и что он делает
