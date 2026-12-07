# Tasks

Реализуется после слияния и архива `add-plan-and-do`: `--skill` у `fibe do` опирается на `DoSpec`/`DoTask`.

Замороженные тесты (пишутся до запуска роя, кандидаты их не меняют):
- `internal/core/skills/skills_test.go` — `DefaultRoots`, `Discover`, `Parse`, `Resolve`, `Prepare`, `DefaultShell`;
- `internal/core/config/skills_config_test.go` — `skills.allow_shell` в слоях;
- `internal/core/run/skills_test.go` — инъекция в `RunTask`, отчёт, неизвестный скилл, `DoTask` со скиллом;
- `cmd/fibe/skills_cmd_test.go` — `fibe skills`, `skillNotes`, справка.

## 1. Пакет `internal/core/skills`

- [x] 1.1 `Root`, `DefaultRoots`, `Skill`, `Shadowed`, `Problem`, `Catalog`, `Discover`, `Parse` (design §1).
- [x] 1.2 `ErrUnknownSkill`, `ShellRunner`, `DefaultShell`, `Applied`, `Request`, `Result`, `Resolve`, `Prepare` (design §1). Проверка: `skills_test.go`.

## 2. Конфигурация

- [x] 2.1 `SkillsConfig`, `Config.Skills`, запрет `allow_shell` в слое репозитория (design §2). Проверка: `skills_config_test.go`.

## 3. `run`

- [x] 3.1 `RunSpec.Skills`/`SkillRoots`, `RunReport.Skills`/`SkillWarnings`, подготовка в `RunTask` (design §3).
- [x] 3.2 `DoSpec.Skills`/`SkillRoots`, проверка имён до планировщика (design §3). Проверка: `skills_test.go`.

## 4. `cmd/fibe`

- [x] 4.1 `--skill` у `fibe run`/`fibe do`, `skillRoots`, `skillNotes` в сводке, `cmdSkills`, ветка `skills`, справка (design §4). Проверка: `skills_cmd_test.go`.

## 5. Документы и итоговая проверка

- [x] 5.1 `DECISIONS.md`: D-023; дизайн §5.3 и §6 (design §6). Отметить пункты этого файла. `go build ./... && go vet ./... && go test -count=1 ./...`, `gofmt -l` пусто.

## 6. Правки по ревью cca6933

- [x] 6.1 `SKILL.md` — не обычный файл или больше `MaxSkillBytes` — `Problem` без зависания (design §1). Проверка: `skills_fix1_test.go`.
- [x] 6.2 Проблемный каталог занимает своё имя: позже найденный одноимённый скилл перекрыт (design §1). Проверка: `skills_fix1_test.go`.
- [x] 6.4 Висячая ссылка на каталог скилла или на `SKILL.md` — `Problem`, имя занято; обычные записи корня молча пропускаются (повторное ревью 76d60f9). Проверка: `skills_fix1_test.go`.
- [x] 6.3 Решения 15–16 в proposal, D-023 (o)–(p) и вопрос владельцу; опечатка «нужен защита».

## Workflow follow-up

- Приёмка, ревью двумя моделями, слияние, пересборка `./fibe`.
- Живая проверка: `fibe skills` на этом репозитории и `~/.claude/skills`; прогон `fibe run --skill <имя>` на пробном репозитории.
- `openspec archive add-skills-loader --yes`; HANDOFF.
