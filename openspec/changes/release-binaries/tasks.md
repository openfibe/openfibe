# Tasks

## 1. Код

- [ ] 1.1 `fibe version`: тест первым, `go test ./cmd/fibe -run TestVersion`
- [ ] 1.2 `scripts/build-release.sh`: прогон на временном клоне с тегом, отказы из спеки проверены
- [ ] 1.3 `.github/workflows/release.yml`

## 2. Проверка

- [ ] 2.1 Архивы Linux запущены в контейнере, macOS arm64 — на этой машине
- [ ] 2.2 Полный гейт с `-race`; `go test ./...` в контейнере Linux
- [ ] 2.3 Ревью `code-reviewer` — «Да»

## 3. Документы

- [ ] 3.1 README: установка из выпуска
- [ ] 3.2 `DECISIONS.md`, архив change'а (после слияния)
- [ ] 3.3 Тег `v0.2.0`, выпуск опубликован, архив скачан и запущен
