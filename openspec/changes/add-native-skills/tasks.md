## 1. Контракт

- [x] 1.1 `executor.SkillRef`, `ExecRequest.Skills`, `ExecResult.SkillsInvoked` (design §1)
- [x] 1.2 `skills.StubBody` (design §2)

## 2. Нативный цикл

- [x] 2.1 Раздел «Скиллы» в системном промпте (design §4)
- [x] 2.2 Инструмент `invoke_skill`: спецификация, перехват, обрезка тела, `SkillsInvoked` (design §5)

## 3. Ядро

- [x] 3.1 Каталог прогона без внедрённых скиллов в `spec` и `swarm.BestOfNOptions.Skills` → `ExecRequest.Skills` кандидатов (design §3)
- [x] 3.2 `CandidateResult.SkillsInvoked` → `report.json` (design §3, §6)
- [x] 3.3 `2026-12-03-openfibe-design.md` §4: строка о каталоге и `invoke_skill` в `NativeExecutor` (конденсация — отдельным change'ем)
