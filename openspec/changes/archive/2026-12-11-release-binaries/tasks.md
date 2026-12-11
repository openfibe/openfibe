# Tasks

## 1. Код

- [x] 1.1 `fibe version`: тест первым, `go test ./cmd/fibe -run TestVersion`
- [x] 1.2 `scripts/build-release.sh`: прогон на временном клоне с тегом, отказы из спеки проверены
- [x] 1.3 `.github/workflows/release.yml`

## 2. Проверка

- [x] 2.1 Архивы Linux запущены в контейнере, macOS arm64 — на этой машине
- [x] 2.2 Полный гейт с `-race`; `go test ./...` в контейнере Linux
- [x] 2.3 Ревью `code-reviewer` — «Да»

## 3. Документы

- [x] 3.1 README: установка из выпуска
- [x] 3.2 `DECISIONS.md`, архив change'а (после слияния)
- [x] 3.3 Тег `v0.2.0`, выпуск опубликован, архив скачан и запущен
