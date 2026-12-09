# Proposal: `fibe doctor --cheap` не требует `claude`

## Why

`fibe doctor` считает отсутствие `claude` в `PATH` отказом всегда (D-037 follow-up (5)), хотя `fibe run --cheap` со встроенным исполнителем (`executor: native`) работает без него: платных вызовов нет, кандидатов ведёт сам `fibe`. Пользователь, который поставил только локальную модель, видит `FAIL` и код 1 на рабочей установке; README говорит об этом оговоркой («`fibe doctor` still reports the missing CLI as a failure»).

## What Changes

- Новый флаг `fibe doctor --cheap`: проверить то, что нужно `fibe run --cheap`. С ним отсутствие `claude` — не отказ, если профиль `default_local` использует встроенный исполнитель; текст проверки говорит, что `claude` не нужен.
- Без флага поведение прежнее (отказ), но текст отказа подсказывает: без `claude` работают только `fibe run` и `fibe bench` с `--cheap`, проверить этот режим — `fibe doctor --cheap`. Подсказка появляется только там, где она верна (локальный профиль — `native`).

## Capabilities

### New Capabilities

Нет.

### Modified Capabilities

- `stand-profiles`: требование «Диагностика стенда и гейта (`fibe doctor`)» — проверка `claude` зависит от флага `--cheap` и исполнителя локального профиля.

## Impact

- `internal/core/run/run.go` (`DoctorOptions.Cheap`, проверка `cli:claude` в `DoctorWith`), `cmd/fibe/main.go` (флаг `--cheap` у `doctor`, строка справки).
- Замороженные тесты: `internal/core/run/doctor_cheap_test.go`, `cmd/fibe/doctor_cheap_cmd_test.go`; ожидание `TestGateTimeoutFlagIsWired` переведено на `DoctorOptions.GateTimeout`.
- README (требования — в том числе фраза «only `fibe run --cheap` … works», верная и для `fibe bench --cheap`, — и таблица команд) и `DECISIONS.md` — после слияния.

## Чего не делаем

- Не проверяем `program` профилей (свой бинарник вместо `claude`) — тема доверия к конфигу репозитория (D-037 follow-up (6)).
- Не добавляем уровень «предупреждение» в отчёт: проверка либо успешна, либо нет.
- `--cheap` не меняет проверки стенда, песочницы и гейта; с `--sandbox` сочетается.
- `Engine.Doctor` (без параметров режима) остаётся прежним: `claude` обязателен.

## Решения, принятые без владельца

1. **Флаг, а не автоматическое смягчение.** Без `claude` не работают `fibe run` в режимах по умолчанию и `--quality`, `fibe do`, `fibe plan`, `fibe select` и `fibe bench` с платной полосой; код 0 у `fibe doctor` без флага значил бы «всё готово» там, где готов один режим. Имя флага то же, что у `fibe run`.
2. **Условие — исполнитель профиля `default_local`.** С `executor: cli` кандидатов ведёт `claude -p`, и `--cheap` без `claude` не работает: отказ остаётся и с флагом. Нет конфигурации или `default_local` — тоже отказ.
3. **При успехе с найденным `claude` текст — путь, как прежде;** «не нужен» пишется только когда его нет.
4. **Тексты — английские** (сообщения пользователю, AGENTS §4): `not found in PATH; not needed for --cheap with the native executor` и `not found in PATH; without it only "fibe run" and "fibe bench" with --cheap work (check that mode with "fibe doctor --cheap")`.
