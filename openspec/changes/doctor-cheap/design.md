# Design: `fibe doctor --cheap`

## Context

`Engine.DoctorWith` (`internal/core/run/run.go`) в цикле по `git`, `go`, `claude` добавляет проверку `cli:<имя>`: нет в `PATH` — отказ с текстом `not found in PATH`, есть — успех с путём. `cmdDoctor` (`cmd/fibe/main.go`) без `--sandbox` вызывает `eng.Doctor`, с `--sandbox` — `eng.DoctorWith`.

## Decisions

### 1. `DoctorOptions.Cheap`

Новое поле `Cheap bool` — «проверить то, что нужно `fibe run --cheap`». `Engine.Doctor` его не задаёт.

### 2. Проверка `cli:claude` в `DoctorWith`

`git` и `go` — как прежде. Для `claude`, когда его нет в `PATH`:

- `native := cfg != nil && cfg.Profiles[cfg.DefaultLocal].Executor == config.ExecutorNative` (при пустом `DefaultLocal` профиля нет — `native` ложно);
- `opts.Cheap && native` → успех, текст `not found in PATH; not needed for --cheap with the native executor`;
- `!opts.Cheap && native` → отказ, текст `not found in PATH; without it only "fibe run" and "fibe bench" with --cheap work (check that mode with "fibe doctor --cheap")`;
- иначе → отказ, текст `not found in PATH` (как прежде).

Когда `claude` найден — успех с путём при любом значении `Cheap`.

### 3. Флаг команды

`cmdDoctor`: `cheap := fs.Bool("cheap", false, "check only what fibe run --cheap needs: claude is not required with the native executor")`. Обе ветки (с песочницей и без) идут через `DoctorWith` с `Cheap: *cheap`; без песочницы поле `Sandbox` остаётся `nil` (не типизированный nil), а `GateTimeout` — значение флага: `DoctorWith` сам разрешает срок через `ResolveGateTimeout`.

### 4. Тесты (пишет оркестратор, заморожены)

- `internal/core/run/doctor_cheap_test.go`: `PATH` на время теста — временный каталог с исполняемыми заглушками `git`, `go` и (в одном тесте) `claude`; стенд — `uxProber()`; гейт не задан.
- `cmd/fibe/doctor_cheap_cmd_test.go`: `HOME` — временный каталог, конфиг репозитория `.fibe/profiles.yaml` с профилем `executor: native` и адресом закрытого порта (проверка стенда неуспешна — код 1, это не предмет теста); проверяется строка `cli:claude` в стандартном выводе с `--cheap` и без него.
- Существующий `TestGateTimeoutFlagIsWired` (`cmd/fibe/gate_timeout_flag_test.go`) искал вызов `Doctor` с пятью аргументами; ожидание переведено на поле `DoctorOptions.GateTimeout` — проверяется то же: срок флага доходит до движка.

## Risks / Trade-offs

- Пользователь с `--cheap` увидит код 0 и решит, что готово всё → текст проверки называет режим, README — тоже.
