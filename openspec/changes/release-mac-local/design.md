# Design

## Context

Выпуск по тегу: workflow собирает архивы `fibe` (4 платформы, `CGO_ENABLED=0`) и приложения (`linux/amd64`, `linux/arm64`, `darwin/amd64` — на машинах своих платформ), запускает каждый, создаёт черновик; `scripts/release-mac-arm64.sh` на Mac сопровождающего собирает и проверяет `darwin/arm64` и публикует черновик. `scripts/build-app.sh` собирает приложение для платформы `go env`.

## Goals / Non-Goals

**Goals:** выпуск не ждёт раннеров macOS GitHub; проверки macOS не слабее прежних (подпись, идентификатор бандла, версия, `fibe report`, сверка коммита).

**Non-Goals:** нотаризация, универсальный бандл (`lipo` двух архитектур), перенос Linux на Mac.

## Decisions

- `build-app.sh` берёт архитектуру из `go env GOARCH`, то есть из `GOARCH` окружения: на Mac с Apple silicon `GOARCH=amd64 scripts/build-app.sh …` даёт архив `darwin_amd64`. Флаг `-arch x86_64` для clang go добавляет сам; проверка `--version` в скрипте сборки идёт под Rosetta 2, строка называет архитектуру сборки (`runtime.GOARCH`).
- `release-mac.sh` повторяет прежний порядок для каждой архитектуры: сборка из тега во временной рабочей копии, проверки бандла, загрузка `fibe_<v>_darwin_<arch>` и `checksums.txt` из черновика, сверка суммы, `fibe version`, `vcs.revision`, `fibe report`; бинарник бандла должен содержать только свою архитектуру (`lipo -archs`) и минимальную macOS 13.0 (`vtool -show-build`); затем обе суммы приложения заменяются в `checksums.txt`, архивы выкладываются с `--clobber`, черновик публикуется. Rosetta 2 проверяется в начале (`arch -x86_64 /usr/bin/true`).
- Workflow: матрицы `app` и `smoke` — только Linux; `collect` ждёт 4 архива `fibe` и 2 приложения.

## Risks / Trade-offs

- SDK Xcode на Mac новее, чем на раннере: совместимость держит `-mmacosx-version-min=13.0` (проверяется `minos` бинарника). Запуск на macOS 13 по-прежнему не проверяется.
- Rosetta 2 исполняет x86_64 на arm64 почти полностью, но не на настоящем Intel-Mac; проверка — только запуск и версия, как была в CI.
