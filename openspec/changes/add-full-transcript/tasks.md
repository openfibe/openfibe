# Tasks

## 1. Полный транскрипт

- [ ] 1.1 `executor.ExecResult.FullOutput` и `swarm.CandidateResult.FullOutput` (`json:"-"`); `runOne` переносит поле (design §2)
- [ ] 1.2 `native.Executor.Run`: вторая копия истории без сжатия, `FullOutput` в `buildResult` при `condensations > 0` (design §1)
- [ ] 1.3 `run.saveArtifacts`: запись `cN.full.json` с правами `0600`, удаление устаревшего файла (design §3)
- [ ] 1.4 Замороженные тесты зелёные: `internal/core/native/full_transcript_test.go`, `internal/core/run/full_transcript_test.go`

## 2. Документы

- [ ] 2.1 README (каталог прогона, раздел о секретах), `DECISIONS.md` D-042
