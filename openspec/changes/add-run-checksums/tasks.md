# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/run/checksums_test.go` (запись сумм в `fibe run`), `internal/core/run/select_checksums_test.go` (сверка в `fibe select`) и `internal/core/run/checksums_unit_test.go` (новые символы: `ErrArtifactMismatch`, перестройка сумм в `saveArtifacts`).

## 1. Контрольные суммы в отчёте `fibe run`

- [x] 1.1 `RunReport.ArtifactSHA256` (`json:"artifact_sha256,omitempty"`), `sha256Hex`, `(*RunReport).setArtifactSum` (design §1). Сумма `task.md` ставится в обеих точках записи `task.md` в `runTask`, в том числе при `mkErr != nil` и при ошибке записи (design §2 п. 1). Проверить замороженным `internal/core/run/checksums_test.go`: после прогона с тремя кандидатами ключ `task.md` совпадает с SHA-256 файла `task.md`; после принятой попытки `test_author` — с SHA-256 дополненного `task.md`; `task.md` только для чтения (запись не удалась) — в `report.json` сумма текста задачи этого прогона.
- [x] 1.2 `saveArtifacts` перестраивает суммы патчей до записи файлов и `report.json`: из карты удаляются все ключи, кроме `task.md`, затем ставятся `c<N>.patch` каждого кандидата из `Candidates` и `repair1.patch` при `Repair != nil` (design §2 п. 2). Проверить тем же файлом:
  - `JUDGE_UNAVAILABLE` на судье repair-кандидата (первый судья `all_incomplete`, `repair(1)` зелёный): ключи ровно `task.md`, `c1.patch`–`c3.patch`, `repair1.patch`, значения совпадают с файлами;
  - каталог прогона `0o555` и `c1.patch` `0o444` с содержимым прошлого прогона: в `report.json` сумма нового патча, она не совпадает с файлом;
  - повторное сохранение не оставляет ключа кандидата, которого нет в `Candidates`, и `repair1.patch` без repair-кандидата; сумма `task.md` сохраняется (`checksums_unit_test.go`).

## 2. Сверка в `fibe select`

- [x] 2.1 `ErrArtifactMismatch`, `verifyArtifact` (design §3). Сверка `task.md` (когда текст взят из него) по тем же сырым байтам до `TrimSpace`; пустой блок — без сверки. Ошибка оборачивается с подсказкой про `--spec`. Проверить замороженным `internal/core/run/select_checksums_test.go`:
  - новый `task.md` при `report.json` прошлого прогона — ошибка с `errors.Is(err, ErrArtifactMismatch)`, текст называет `task.md` и `report.json`, исполнитель не вызывался, `report.json` побайтно прежний;
  - с `--spec` тот же каталог — судья вызван, получил текст из `--spec`, ветка создана.
- [x] 2.2 `loadCandidates` возвращает `([]swarm.CandidateResult, error)` и сверяет патчи только зелёных недисквалифицированных кандидатов. `candidateWithPatch` сверяет `repair1.patch` после чтения. Проверить тем же файлом:
  - несовпадение `c1.patch` — ошибка, называющая `c1.patch`, без вызова судьи; `paid_calls`, `report.json`, `judge.json` и патчи побайтно прежние, ветки нет;
  - несовпадение `repair1.patch` — ошибка, называющая `repair1.patch`;
  - карта без ключа `c2.patch` при зелёном кандидате 2 — ошибка, называющая `c2.patch`;
  - несовпадение `c3.patch` у кандидата с непройденным гейтом не мешает: судья вызван по 1 и 2, ветка создана;
  - все файлы совпадают — `winner`, ветка, в перезаписанном `report.json` тот же блок `artifact_sha256`;
  - отчёт без `artifact_sha256` (ключ удалён из JSON) и изменённый `c1.patch` — судья вызван без сверки, ветка создана;
  - удалённый `c1.patch` при наличии карты — кандидат пропущен, как раньше, судья получает кандидатов 2 и 3; удалённый `task.md` без `--spec` — прежняя ошибка об отсутствии текста задачи;
  - несовпадают `task.md` и `c2.patch` — ошибка называет `task.md`;
  - отчёт без блока после `fibe select` по-прежнему без `artifact_sha256`; отчёт с блоком — блок после вызова судьи тот же.

- [x] 2.3 (ревью `665d7a7`, Minor 1 «чинить») Решение 1 при repair-кандидате и порядок `c<N>.patch` → `repair1.patch` — сценарии дельты и тест `internal/core/run/select_checksums_fix1_test.go`: несовпадение `c1.patch` при repair-кандидате — отказ, называющий `c1.patch`, без вызова судьи, `paid_calls` прежний; несовпадают `c2.patch` и `repair1.patch` — ошибка называет `c2.patch`. Код не меняется (проверен мутацией `vErr != nil && report.Repair == nil` — тест падает).

## 3. Документы и итоговая проверка

- [x] 3.1 `DECISIONS.md`: запись D-020 (design §5): факт (D-016 follow-up итогового ревью 1 и 2, остаточный риск D-016), решение (§1–§3, решения 1–4 из `proposal.md`). В D-016 у follow-up итогового ревью (1) и (2) — пометка «**Закрыто в D-020.**». Проверить `go build ./... && go vet ./... && go test -count=1 ./...` и `gofmt -l` (пусто).

## Workflow follow-up

- Приёмка ветки `fibe/add-run-checksums`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- Живая проверка бинарником с ветки до слияния: искусственный `JUDGE_UNAVAILABLE` не воспроизвести без отказа судьи, поэтому — `report.json` из прогона, у которого статус вручную выставлен в `JUDGE_UNAVAILABLE`, и подменённый `c1.patch`: `fibe select` отказывает без платного вызова.
- Живая проверка D-018 (длительность шага `probes`), если зонды будут в пакете `run`.
- `openspec archive add-run-checksums --yes`; в `HANDOFF.md` пункт 2 приоритета 1 закрыт.
