# Design

## Context

Мотивация — `proposal.md`. Текущее состояние:

- `Engine.Doctor(ctx, repoRoot, cfg, gateCmd)` (`internal/core/run/run.go`) запускает `gate.Run(ctx, repoRoot, gateCmd, 2*time.Minute)`; при `err == nil` добавляет проверку `gate` с `OK: true` и текстом `запускается (passed=%v exit=%d dur=%s)` — истёкший срок (`Result.TimedOut`) не отличается от красного гейта. Вызовов `Doctor` в тестах нет.
- `RunTask` выставляет `spec.GateTimeout = 5 * time.Minute`, если он не задан; дальше один `spec.GateTimeout` уходит в `gate.Preflight`, в `swarm.BestOfNOptions.GateTimeout` (рой, а через `Base: swarmOpts` — `repair(1)` и эскалация) и в `selector` для `go test` зондов (`opts.GateTimeout`, свой запасной срок 2 минуты в `selector` срабатывает только при нуле и после этого change'а недостижим из `RunTask`). `cmd/fibe` `GateTimeout` не передаёт — флага нет.
- `gate.Run` при `pr.TimedOut` возвращает `Result{Passed: false, TimedOut: true, ExitCode: -1}` и `nil`. `gate.Preflight` в `red_green` проверяет только `res.Passed` — истёкший срок проходит как RED; в `regression` даёт ошибку «базовый коммит не проходит гейт в режиме regression (exit=-1)».
- `config.Config` содержит `GateCmd` (`gate_cmd`), слияние слоёв — `mergeConfig` (непустое значение слоя репозитория переопределяет), разбор слоя — `readLayer`, ошибка оборачивается в `Load` текстом `загрузка конфига <путь>: ...`.
- `cmdRun` и `cmdDoctor` разбирают флаги `flag.FlagSet` с `ContinueOnError`; ошибка разбора — код `2`.
- `fibe select` гейтов не запускает — флаг ему не нужен.

## Goals / Non-Goals

**Goals:**
- `fibe doctor` и `fibe run` в одном репозитории запускают гейт с одним сроком; срок можно поднять флагом или один раз в конфигурации.
- Истёкший срок гейта не выдаётся ни за `[OK]` в `doctor`, ни за RED на предполётной проверке.

**Non-Goals:**
- Признак истёкшего срока гейта у кандидатов в `report.json` и сводке (сейчас кандидат красный, признак только в `c<N>.gate.log` неявно) — follow-up.
- Отдельный срок для `go test` зондов, срок агента (`--timeout`), `fibe select`.
- `fibe doctor` с красным гейтом (`exit > 0`) остаётся `OK` — проверяется запускаемость.

## Decisions

1. **Константа и выбор срока (`internal/core/run`).**
   ```go
   // DefaultGateTimeout — срок гейта, если он не задан ни флагом, ни gate_timeout_min.
   const DefaultGateTimeout = 5 * time.Minute

   // ResolveGateTimeout выбирает срок гейта: d, если он больше нуля; иначе
   // gate_timeout_min конфигурации, если он больше нуля; иначе DefaultGateTimeout.
   func ResolveGateTimeout(d time.Duration, cfg *config.Config) time.Duration
   ```
   `cfg == nil` — как пустая конфигурация. `RunTask` заменяет `if spec.GateTimeout <= 0 { ... 5 * time.Minute }` на `spec.GateTimeout = ResolveGateTimeout(spec.GateTimeout, spec.Config)`; `Doctor` вызывает его же. Одна функция для обоих путей — то, ради чего change: `doctor` не может разойтись с `run`. Выбранный срок пишется в отчёт: поле `RunReport.GateTimeoutSec float64 \`json:"gate_timeout_sec"\`` (рядом с `GateCmd`) заполняется `spec.GateTimeout.Seconds()` там же, где `GateCmd`, — иначе срок `fibe run` снаружи не наблюдаем и сценарии выбора срока не проверить чёрным ящиком. `fibe select` поле не трогает (читает и переписывает отчёт целиком).

2. **Конфигурация (`internal/core/config`).** Поле `GateTimeoutMin int \`yaml:"gate_timeout_min,omitempty" json:"gate_timeout_min,omitempty"\`` в `Config`. `mergeConfig`: `if src.GateTimeoutMin != 0 { dst.GateTimeoutMin = src.GateTimeoutMin }` (как `GateCmd`: `0` в слое репозитория не сбрасывает глобальное значение). `readLayer` после разбора YAML: `GateTimeoutMin < 0` → `fmt.Errorf("gate_timeout_min должен быть неотрицательным: %d", v)`; `Load` уже добавляет путь слоя к ошибке.

3. **`Engine.Doctor` со сроком.** Сигнатура: `Doctor(ctx, repoRoot string, cfg *config.Config, gateCmd string, gateTimeout time.Duration) *DoctorReport`; срок — `ResolveGateTimeout(gateTimeout, cfg)`. Ветки проверки `gate`:
   - `err != nil` — как сейчас (`FAIL`, текст ошибки; в том числе отмена по сигналу).
   - `gRes.TimedOut` — `FAIL`, текст `не уложился в срок <срок> (dur=<dur>): увеличьте --gate-timeout или gate_timeout_min`.
   - иначе — `OK`, текст `запускается (passed=%v exit=%d dur=%s срок=%s)`.
   Срок печатается `time.Duration.String()` (`5m0s`, `200ms`). Имена флага и ключа в тексте ядра — по прецеденту `gate.Preflight` (`--gate-mode regression`).
   *Альтернатива* — структура `DoctorSpec` вместо пятого параметра: чище при росте числа параметров, но вызов один, а замороженные тесты проще писать против позиционного вызова; отложено до следующего параметра.

4. **`gate.Preflight`: истёкший срок — ошибка.** Сентинел
   ```go
   // ErrGateTimeout — гейт не завершился до истечения срока.
   var ErrGateTimeout = errors.New("гейт не уложился в срок")
   ```
   В обеих ветках (`red_green`, `regression`) сразу после `Run` без ошибки: сначала `if ctx.Err() != nil { return res, fmt.Errorf("выполнение гейта прервано: %w", ctx.Err()) }` — отмена контекста вызывающего (сигнал) важнее истёкшего срока, когда они совпали (`gate.Run` проверяет `TimedOut` раньше отмены); затем `if res.TimedOut { return res, fmt.Errorf("предполётный гейт: %w %s: увеличьте --gate-timeout или gate_timeout_min", ErrGateTimeout, timeout) }` — проверка стоит до проверок `Passed`, поэтому в `regression` не доходит до «базовый коммит не проходит». `RunTask` оборачивает как сейчас (`предполётная проверка гейта: ...`) — ошибка до создания каталога прогона и рабочих копий кандидатов. `ModeNone` гейт не запускает — без изменений. `swarm` и `selector` сентинел не используют: истёкший гейт кандидата остаётся красным (Non-Goals).

5. **`cmd/fibe`: флаг `--gate-timeout`.** У `cmdRun` и `cmdDoctor`: `gateTimeoutMin = fs.Int("gate-timeout", 0, "срок гейта в минутах (0 — gate_timeout_min из конфига, иначе 5)")`. Сразу после `fs.Parse`: `if *gateTimeoutMin < 0 { fmt.Fprintf(os.Stderr, "fibe <cmd>: --gate-timeout должен быть неотрицательным: %d\n", v); return 2 }` — до `filepath.Abs`, чтения `--spec`, загрузки конфигурации. В `RunSpec` — `GateTimeout: time.Duration(*gateTimeoutMin) * time.Minute`; в `Doctor` — тем же выражением. Справка `usage` (`fibe doctor [флаги]`) не меняется. `cmdSelect` — без изменений.

6. **Замороженные тесты.**
   - `internal/core/config/gate_timeout_test.go`: два слоя на `t.TempDir()` — репозиторий переопределяет глобальный; ключ только в глобальном; `0` в слое репозитория не сбрасывает; отрицательное значение в слое — ошибка, текст называет `gate_timeout_min` и путь файла слоя; остальные ключи верхнего уровня по-прежнему переопределяются слоем репозитория (страховка).
   - `internal/core/run/gate_timeout_test.go`: `ResolveGateTimeout` — флаг > конфиг > умолчание, `nil`-конфиг, `0` во флаге; `Doctor` с `cfg == nil` (проверка стенда пропускается), гейт `sleep 5` и сроком `300ms` — проверка `gate` `FAIL`, `rep.OK == false`, текст содержит `300ms`, `--gate-timeout`, `gate_timeout_min`, длительность вызова меньше 5 с; гейт `exit 3` — `OK`, `passed=false`, `exit=3`, `срок=`; гейт `true` с `cfg.GateTimeoutMin = 10` и нулевым сроком — текст содержит `срок=10m0s`; `RunTask` в `red_green` с гейтом `sleep 5` и `GateTimeout = 300ms` (стабы `Executor`, как в `run_test.go`) — ошибка, `errors.Is(err, gate.ErrGateTimeout)`, текст называет срок, `--gate-timeout` и `gate_timeout_min`, стаб исполнителя не вызывался, каталога `.fibe/runs/<id>` нет; то же в `regression` — ошибка не содержит «не проходит гейт»; `RunTask` с быстрым гейтом и стабами при `GateTimeout = 0` и `Config.GateTimeoutMin = 10` — `report.GateTimeoutSec == 600` и `gate_timeout_sec` в `report.json`; при `GateTimeout = 3*time.Minute` и том же конфиге — `180`; без того и другого — `300`; тест исходников: `RunTask` и `Doctor` вызывают `ResolveGateTimeout`, в `run.go` нет `2*time.Minute` и `5 * time.Minute` вне `DefaultGateTimeout`.
   - `internal/core/gate/gate_timeout_test.go`: `Preflight` в обоих режимах с гейтом `sleep 5` и сроком `300ms` — `errors.Is(err, ErrGateTimeout)`, `res.TimedOut`, вызов короче 5 с, потомков нет (как в `cancel_test.go`); гейт `exit 1` в срок — `red_green` без ошибки (страховка); контекст, отменённый во время гейта `sleep 5` при сроке `300ms` (отмена раньше срока), и уже отменённый контекст с истёкшим сроком — `errors.Is(err, context.Canceled)`, не `ErrGateTimeout`.
   - `cmd/fibe/gate_timeout_flag_test.go`: `cmdRun([]string{"--gate-timeout", "-1", ...})` и `cmdDoctor([]string{"--gate-timeout", "-1"})` возвращают `2` (stderr через подмену `os.Stderr` — сообщение называет `--gate-timeout`); `cmdRun` с `-1` и несуществующим `--spec` — всё равно `2` (проверка до чтения `--spec`); тест исходников: `cmdRun` передаёт `GateTimeout` в `RunSpec`, `cmdDoctor` передаёт срок в `Doctor`.
   Красные на базе: всё, кроме «гейт `exit 1` в срок — `red_green` без ошибки». Компиляционные — только символы `ResolveGateTimeout`, `DefaultGateTimeout`, `gate.ErrGateTimeout`, `Config.GateTimeoutMin`, `RunReport.GateTimeoutSec`, пятый параметр `Doctor`.

7. **Документы.** `DECISIONS.md`: запись `D-017` (факт D-016 (6) и дыра предполётной проверки; решения 1–5; выбор владельца по ключу конфигурации и по `OK` для красного гейта в `doctor`); в follow-up'е ревью D-016 — пометка «закрыто в D-017» у пункта (6). `profiles.example.yaml`: строка `gate_timeout_min: 10` с комментарием после `gate_cmd`. `HANDOFF.md` — вне репозитория, не трогается.

## Risks / Trade-offs

- [**BREAKING**: прогон, базовый гейт которого дольше срока, теперь падает на предполётной проверке] → Раньше такой прогон стартовал и, скорее всего, давал всех кандидатов красными по сроку (гейт кандидата не быстрее базового), то есть тратил часы и платные вызовы впустую. Ошибка называет срок и способ его поднять.
- [Гейт проекта растёт ~25 с за change и через несколько change'ей перерастёт 5 минут] → Задаётся один раз `gate_timeout_min` в `.fibe/profiles.yaml`; в `profiles.example.yaml` — 10 минут; в неотслеживаемом `.fibe/profiles.yaml` OpenFibe — выставить при слиянии.
- [Пятый позиционный параметр `Doctor`] → Вызовов два (`cmd/fibe` и тесты); меняется сигнатура внутреннего пакета, внешних потребителей нет.
- [Тесты со `sleep` и сроком 300 мс могут мигать под нагрузкой] → Проверяется только «срок истёк» (300 мс против 5 с — запас на порядок) и «вызов короче 5 с»; гонка «процесс завершился сам ровно на сроке» не проверяется.
