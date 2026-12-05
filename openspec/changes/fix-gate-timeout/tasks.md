# Tasks

Замороженные тесты (пишутся до запуска роя, не изменяются кандидатами): `internal/core/config/gate_timeout_test.go`, `internal/core/run/gate_timeout_test.go`, `internal/core/gate/gate_timeout_test.go`, `cmd/fibe/gate_timeout_flag_test.go`.

## 1. Срок гейта в конфигурации (`config`)

- [ ] 1.1 Поле `Config.GateTimeoutMin` (`gate_timeout_min`), слияние слоёв в `mergeConfig`, отказ на отрицательном значении в `readLayer` (design §2); проверить замороженным `internal/core/config/gate_timeout_test.go`: слой репозитория переопределяет глобальный; ключ только в глобальном слое; `0` в слое репозитория не сбрасывает глобальное значение; отрицательное значение — ошибка, называющая `gate_timeout_min` и путь файла слоя.

## 2. Выбор срока и `fibe doctor` (`run`)

- [ ] 2.1 `DefaultGateTimeout`, `ResolveGateTimeout` и их вызов в `RunTask` вместо зашитых 5 минут, поле отчёта `GateTimeoutSec` (`gate_timeout_sec`) (design §1); проверить замороженным `internal/core/run/gate_timeout_test.go`: флаг > конфиг > умолчание, `nil`-конфиг, нулевой срок при заданном конфиге; `RunTask` со стабами — `gate_timeout_sec` в `report.json` равен `600` (конфиг 10), `180` (срок 3 мин при конфиге 10), `300` (ничего не задано); тест исходников — `RunTask` вызывает `ResolveGateTimeout`, в `run.go` нет зашитых `2*time.Minute` и `5 * time.Minute` вне `DefaultGateTimeout`.
- [ ] 2.2 `Engine.Doctor` с пятым параметром срока, ветка `FAIL` при `TimedOut`, срок в тексте `OK` (design §3); проверить тем же файлом: гейт `sleep 5` при сроке `300ms` — `FAIL`, `rep.OK == false`, текст называет `300ms`, `--gate-timeout` и `gate_timeout_min`, вызов короче 5 с; гейт `exit 3` — `OK`, `passed=false`, `exit=3`, `срок=`; гейт `true` при `GateTimeoutMin = 10` и нулевом сроке — `срок=10m0s`; тест исходников — `Doctor` вызывает `ResolveGateTimeout`.

## 3. Предполётная проверка (`gate`, `run`)

- [ ] 3.1 Сентинел `gate.ErrGateTimeout` и ошибка `Preflight` при `TimedOut` в обоих режимах до проверок `Passed` (design §4); проверить замороженным `internal/core/gate/gate_timeout_test.go`: `red_green` и `regression` с гейтом `sleep 5` при сроке `300ms` — `errors.Is(err, ErrGateTimeout)`, `res.TimedOut`, вызов короче 5 с, потомков нет; гейт `exit 1` в срок в `red_green` — без ошибки; отмена контекста во время гейта и отменённый контекст при истёкшем сроке — `errors.Is(err, context.Canceled)`, не `ErrGateTimeout`.
- [ ] 3.2 Сквозной путь `RunTask` (кода сверх 3.1 не требует); проверить замороженным `internal/core/run/gate_timeout_test.go`: `red_green` с гейтом `sleep 5` и `GateTimeout = 300ms` — ошибка `errors.Is(err, gate.ErrGateTimeout)`, текст называет срок, `--gate-timeout` и `gate_timeout_min`, стаб исполнителя не вызывался, каталога `.fibe/runs/<id>` нет; `regression` — то же, текст без «не проходит гейт».

## 4. Флаг `--gate-timeout` (`cmd/fibe`)

- [ ] 4.1 Флаг у `cmdRun` и `cmdDoctor`, отказ с кодом `2` на отрицательном значении сразу после разбора, передача срока в `RunSpec.GateTimeout` и `Doctor` (design §5); проверить замороженным `cmd/fibe/gate_timeout_flag_test.go`: `--gate-timeout -1` у `run` и `doctor` — код `2`, сообщение называет `--gate-timeout`; `run` с `-1` и несуществующим `--spec` — код `2`; тест исходников — `cmdRun` передаёт `GateTimeout`, `cmdDoctor` передаёт срок в `Doctor`.

## 5. Документы и итоговая проверка

- [ ] 5.1 `profiles.example.yaml`: `gate_timeout_min: 10` с комментарием; `DECISIONS.md`: запись `D-017` и пометка «закрыто в D-017» у пункта (6) follow-up'а ревью D-016 (design §7); проверить `go build ./... && go vet ./... && go test -count=1 ./...`.

## Workflow follow-up

- Приёмка ветки `fibe/fix-gate-timeout`, ревью двумя моделями, слияние в `main`, пересборка `./fibe`.
- В неотслеживаемом `.fibe/profiles.yaml` выставить `gate_timeout_min: 10`; `./fibe doctor` — строка `gate` `OK` с `passed=true`.
- `openspec archive fix-gate-timeout --yes`.
