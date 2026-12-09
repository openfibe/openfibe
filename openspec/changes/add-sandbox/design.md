# Design

## Context

Код кандидата исполняется в двух местах, оба идут через `proc.Run`:

- `gate.Run` (`sh -c <команда гейта>`) — его зовут `swarm` (гейт кандидата), `selector` (ячейки зондов), `testauthor` (гейт шага), `run` (предполётный гейт и `Doctor`);
- инструмент `terminal` в `native/tools` — слова команды уходят в `proc.Run` без шелла.

Исполнитель `cli` запускает `claude` на машине пользователя; код кандидата он исполняет через свои инструменты `Bash(go *)` и `Bash(find *)` (`-exec`).

Существующие `*_test.go` заморожены, поэтому сигнатуры экспортируемых функций не меняются: новое поведение добавляется новыми функциями и полями.

## Goals / Non-Goals

**Goals:**
- `--sandbox` уводит исполнение кода кандидата в контейнер без сети и без доступа к файлам пользователя.
- Без флага поведение и производительность прежние.
- Всё проверяется без docker: команда рантайма собирается детерминированно и исполняется подменяемой функцией.

**Non-Goals:**
- Исполнитель `cli` и платная полоса в контейнере (им нужна сеть и вход в подписку).
- Проверка аргументов `git` в `terminal` (D-037 follow-up 2).
- Ограничения памяти и процессора, отравление общего кэша сборки, песочница по умолчанию, колонка в журнале.

## Decisions

### 1. Пакет `internal/core/sandbox`

```go
// Env — среда, в которой исполняется код кандидата.
type Env interface {
    // Run исполняет name args в каталоге dir. Контракт результата и ошибки — как у proc.Run.
    Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error)
    // Check проверяет готовность среды до прогона.
    Check(ctx context.Context) error
    // Info описывает среду для отчёта; у машины пользователя — нулевое значение.
    Info() Info
}

type Info struct {
    Runtime string `json:"runtime"`
    Image   string `json:"image"`
}

// Host — машина пользователя: proc.Run без изменений, Check всегда nil.
type Host struct{}

// Options — настройки контейнерной среды.
type Options struct {
    Runtime    string // "docker" | "podman"; пусто — docker
    Image      string // обязателен
    ModCache   string // кэш модулей хоста; пусто — не монтируется
    BuildCache string // каталог кэша сборки песочницы; обязателен
    UID, GID   int    // пользователь команды в контейнере
    // Exec — запуск команды рантайма; nil — proc.Run с proc.DefaultGracePeriod.
    Exec func(ctx context.Context, name string, args ...string) (proc.Result, error)
}

func NewContainer(opts Options) (*Container, error) // ошибка: пустой Image или BuildCache, неизвестный Runtime
var ErrRuntime = errors.New("песочница: контейнер не запустился")
```

`nil` вместо `Env` везде означает машину пользователя.

### 2. Команда рантайма

`Container.Run(ctx, dir, name, args...)` вызывает `Exec(ctx, <runtime>, ...)` с аргументами в этом порядке:

```
run --rm --name fibe-<16 hex> --label fibe.sandbox=1
--network none --pull never --init
--cap-drop ALL --security-opt no-new-privileges --pids-limit 4096
--user <UID>:<GID>            (+ для podman: --userns keep-id)
--workdir <dir>
-v <dir>:<dir>
-v <ModCache>:/go/pkg/mod:ro  (только если ModCache задан)
-v <BuildCache>:/gocache
-e HOME=/tmp -e GOCACHE=/gocache -e GOMODCACHE=/go/pkg/mod
-e GOPROXY=off -e GOFLAGS=-buildvcs=false -e GOTOOLCHAIN=local
<image> <name> <args...>
```

- Имя контейнера — случайное на каждый вызов (`crypto/rand`).
- Рабочая копия монтируется по своему же пути: пути в выводе компилятора и абсолютные пути агента совпадают с путями на машине.
- `--init` — чтобы `sh` в роли PID 1 не игнорировал сигналы.
- Окружение не передаётся: в команде только перечисленные `-e`.

### 3. Завершение, срок, сбой рантайма

- Результат и ошибка `Exec` возвращаются как есть, с двумя исключениями.
- **Снятие контейнера.** Если `ctx` отменён или истёк к моменту возврата `Exec` (`ctx.Err() != nil`) либо результат помечен `TimedOut`, синхронно вызывается `Exec(<новый контекст на 10 с>, <runtime>, "rm", "-f", <имя>)`; его ошибка игнорируется, результат и ошибка команды не меняются. Синхронно — чтобы контейнер не пережил процесс `fibe`; цена — до 10 с задержки возврата при зависшем рантайме. При штатном завершении без отмены и срока `rm` не вызывается (`--rm` уже удалил контейнер).
- **Код 125.** `ExitCode == 125` без отмены и срока → ошибка `fmt.Errorf("%w: %s", ErrRuntime, <stderr рантайма>)`. Так сообщают о незапустившемся контейнере и `docker run`, и `podman run`. Коды 126 и 127 (команду нельзя исполнить, команды нет в образе) — результат команды, как у `sh`.

### 4. Проверка среды

`Container.Check(ctx)`: `Exec(ctx, <runtime>, "image", "inspect", <image>)`. Ошибка запуска или ненулевой код → ошибка с текстом: рантайм, образ, stderr и подсказка `<runtime> pull <image>`.

### 5. Гейт

`gate.RunIn(ctx, env sandbox.Env, dir, gateCmd, timeout)` — тело прежнего `gate.Run`, но команда идёт через `env.Run(runCtx, dir, "sh", "-c", gateCmd)`; `env == nil` → `sandbox.Host{}`. `gate.Run` становится обёрткой `RunIn(ctx, nil, …)`. Ошибка, оборачивающая `sandbox.ErrRuntime`, возвращается как ошибка (не красный результат), хотя код выхода положительный. `gate.PreflightIn(ctx, env, dir, mode, gateCmd, timeout)` — так же; `gate.Preflight` — обёртка.

### 6. Передача среды

Новые поля, нулевое значение — машина пользователя:

- `run.RunSpec.Sandbox sandbox.Env`, `run.DoSpec.Sandbox sandbox.Env`;
- `swarm.BestOfNOptions.Sandbox` (repair и эскалация получают её через `Base`), `selector.ProbeOptions.Sandbox`, `selector.JudgeOptions.Sandbox`, `testauthor.Options.Sandbox`; `runAdvisoryCritic` получает среду параметром;
- `executor.ExecRequest.Sandbox sandbox.Env`;
- `tools.Options.Sandbox sandbox.Env`;
- `bench.Options.Sandbox sandbox.Env` (уходит в `RunSpec` каждой задачи).

`RunTask` при `spec.Sandbox != nil` первым делом после проверок аргументов (до опроса стенда) зовёт `spec.Sandbox.Check(ctx)`; ошибка → `fmt.Errorf("fibe run: песочница: %w", err)`. Затем среда передаётся в каждый гейт (предполётный, рой, `test_author`, зонды, repair, эскалация) и в **каждый** запрос исполнителю, включая запросы только на чтение (судья, критик): у встроенного исполнителя `terminal` доступен и в этом режиме.

`DoSpec.Sandbox sandbox.Env`: `DoTask` зовёт `Check` первым действием — до проверки скиллов и до планировщика; ошибка → `fmt.Errorf("fibe do: песочница: %w", err)`; среда уходит в `RunSpec`. `bench.Run` зовёт `Check` один раз до первой задачи и до создания каталога бенча; ошибка возвращается вызывающему (код выхода 1).

Ячейка матрицы зондов, чей запуск вернул ошибку `sandbox.ErrRuntime`, — ошибка шага зондов (`RunBlindProbes` возвращает её, прогон деградирует до выбора без зондов с текстом рантайма в `probes_unavailable`), а не `compile_error`: иначе исправный зонд молча ушёл бы в `skipped_files`.

`fibe select` среду не получает: гейтов он не запускает, а объект `sandbox` отчёта переносит как есть (поле структуры отчёта). Запрос судьи у него идёт в режиме только чтения, белый список `terminal` которого (`ls`, `cat`, `git diff`, `git status`) код кандидата не исполняет; рабочая копия судьи — чистая база без патчей.

`RunReport.Sandbox *sandbox.Info` (`json:"sandbox,omitempty"`) — `Info()` среды, если она задана.

### 7. Терминал встроенного исполнителя

`native.Executor.Run` передаёт `req.Sandbox` в `tools.Options.Sandbox`. В `terminal` после проверок белого списка, композиций и опасных флагов: если `Sandbox != nil` и первое слово не `git` — `Sandbox.Run(tctx, root, words[0], words[1:]...)`; иначе прежний `proc.Run`. Формат ответа (`exit=<код>` и вывод) и обработка срока не меняются. Ошибка `ErrRuntime` — ошибка инструмента с её текстом.

### 8. Исполнитель `cli`

`buildInvocation` при `req.Sandbox != nil` в пишущих режимах исключает `Bash(go *)` и `Bash(find *)` из `--allowedTools` и добавляет оба в `--disallowedTools`. Режим только чтения не меняется.

### 9. Конфиг

```go
type SandboxConfig struct {
    Runtime string `yaml:"runtime,omitempty" json:"runtime,omitempty"`
    Image   string `yaml:"image,omitempty"   json:"image,omitempty"`
}
// Config.Sandbox SandboxConfig `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
```

Слой репозитория, где задано хотя бы одно поле `sandbox`, → ошибка загрузки вида `загрузка конфига <путь>: sandbox задаётся только в глобальном конфиге (~/.config/fibe/profiles.yaml)`. `runtime` вне `""`, `docker`, `podman` → ошибка, содержащая `sandbox.runtime`.

### 10. Doctor

`Engine.DoctorWith(ctx, DoctorOptions{RepoRoot, Config, GateCmd, GateTimeout, Sandbox})`; `Doctor` — обёртка с пустой средой. Существующий тест исходников `TestGateTimeoutIsResolvedInOnePlace` требует, чтобы сам метод `Doctor` вызывал `ResolveGateTimeout`: обёртка разрешает срок и передаёт его в `DoctorWith` (повторное разрешение положительный срок не меняет). При заданной среде после проверки стенда добавляется проверка `sandbox`: успех — `runtime=<…> image=<…>`, отказ — текст ошибки `Check`. При отказе проверка `gate` не выполняется. Гейт идёт через `gate.RunIn`.

### 11. CLI

Флаг `--sandbox` у `run`, `do`, `bench`, `doctor`. В `cmdDoctor` без флага остаётся прежний вызов `eng.Doctor(ctx, repo, cfg, gate, срок)` с пятью аргументами (его проверяет существующий тест исходников `TestGateTimeoutFlagIsWired`), с флагом — `eng.DoctorWith`; оба вызова разом не делаются: с песочницей гейт на машине пользователя не запускается. Общая функция `cmd/fibe` строит среду из конфига: пустой `sandbox.image` → сообщение `<команда>: --sandbox: в общем конфиге не задан sandbox.image` и код 1; `ModCache` — вывод `go env GOMODCACHE` (сбой — без кэша модулей); `BuildCache` — `<os.UserCacheDir()>/fibe/sandbox/gocache`, создаётся с правами `0700`; `UID`/`GID` — `os.Getuid()`/`os.Getgid()`. В сводке `fibe run` — строка `песочница: <runtime> <image>`.

### 12. Документы

README (англ.): подраздел про `--sandbox` в «Security model»: что уходит в контейнер; что остаётся на машине пользователя — команды `git` терминала (аргументы не проверяются), сам `claude` исполнителя `cli` и платной полосы с его файловыми инструментами, `.claude/settings.json` репозитория с хуками (исполняются на машине и в режиме песочницы), конфиг репозитория (`program`, `base_url`); общий кэш сборки можно отравить; без сети новые зависимости не скачаются; с `--sandbox` советуется исполнитель `native`; `fibe select` песочницу не использует (команды судьи только на чтение идут на машине); Docker проверен, Podman — нет. Фраза «There is no OS sandbox yet» и строка «planned but not implemented» переписываются. `examples/*.yaml`: закомментированный раздел `sandbox`. Дизайн §5.14 п. 2 и D-039.

## Risks / Trade-offs

- [Podman не проверен вживую] → в README сказано прямо; аргументы закреплены тестом.
- [Docker Desktop на macOS: медленные bind-mount'ы, каждый вызов `terminal` — отдельный контейнер] → цена изоляции; гейт Go-проекта с тёплым кэшем сборки остаётся в пределах срока.
- [Общий кэш сборки можно отравить] → известное ограничение (proposal, решение 4).
- [Гейт с кодом 125 примут за сбой песочницы] → редкий случай, ошибка безопасна (proposal, решение 7).
- [Образ без нужных утилит гейта (`make`, линтеры)] → образ выбирает пользователь; ошибка видна в выводе гейта.
- [Имена контейнеров после аварийного завершения `fibe`] → метка `fibe.sandbox=1` позволяет найти и удалить их вручную.
