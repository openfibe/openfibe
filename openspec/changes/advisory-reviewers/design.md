# Design

## Context

Мотивация — proposal.md, требования — `specs/`. Что есть в коде сейчас:

- Победитель собирается в ветку в двух местах: в конце `runTask` (`internal/core/run/run.go`, шаг 7) и в `selectTask` (`select.go`).
- Образец ревьюера — `runAdvisoryCritic`: чистая копия `frozenSHA`, патч в промпте через `gitx.TextPatch`, `ModeReadOnly`. Ответ — сырой текст, вызов один и бесплатный.
- `report.Judge` и JSON-схема судьи задают стиль типизированного ответа: `StructuredOutput`, при пустом — разбор `ResultText`.
- `native.Executor.Run` отказывает любому `kind`, кроме `local_stand`, и сам шлёт непотоковый `/v1/messages` с ключом `local`. Сервисы с ключом и формат `openai` умеет только `native.StreamClient`, им пользуется диалог.
- Ключи лежат в `secrets.Store`. Хранилище по системе выбирает `DefaultKeys` в `gui/internal/app`, корневой модуль и `cmd/fibe` его не видят.
- `config.checkModeKeys` отвергает незнакомые ключи режима. `Config.Uses` (его зовёт `DeleteProfile`) знает только скалярные ссылки на профиль.
- `runExitCode` при сигнале всегда даёт 130, каким бы ни был статус отчёта.
- `chat.endRun` при любой отмене ставит прогону `RunInterrupted`, а карточка предлагает применение только у `finished`.

## Goals / Non-Goals

**Goals:**
- один шаг ревью, общий для `RunTask` и `SelectTask`;
- пакет `review` не знает о рое и отчёте: его сможет взять будущая `fibe review`;
- ключ сервиса не проходит через `ExecRequest`, отчёт и транскрипт.

**Non-Goals:**
- перевод стенда на потоковый клиент: путь `local_stand` в `native.Run` не меняется;
- сохранение транскриптов ревьюеров и их строк в журнале;
- проверка ревьюеров в `fibe doctor`: их сбой не ломает прогон и виден в отчёте.

## Decisions

### 1. Конфиг

- `ModeSettings.Reviewers []string` (`yaml:"reviewers,omitempty"`), `Mode.Reviewers []string` (`json:"reviewers,omitempty"`). `modeParams` получает `reviewers` у `balanced` и `quality`.
- `validateModes` проверяет список по спеке `run-modes`. Семейства сравниваются после `TrimSpace` и `ToLower`, как в `swarm.ValidateCrossFamily`. Предел — `maxReviewers = 3`.
- `checkAPIRoles` не меняется: `reviewers` в его списке ролей нет. Текст ошибки «it can only lead a chat» становится «it can only lead a chat or review».
- `Config.Uses` называет `modes.<режим>.reviewers`.
- `Mode` со срезом перестаёт быть сравнимым через `==`. Так его сравнивал один тест, `TestBenchRecordsMode`: там `!=` заменён на `reflect.DeepEqual`, проверка та же. `bench compare` сравнивает поля.

### 2. Пакет `internal/core/review`

```go
type Options struct {
    TaskID, TaskPrompt, FrozenBase, Patch, AuthorFamily string
    Reviewers        []config.Profile // в порядке конфига
    AgentTimeout     time.Duration
    IsolatedSnapshot bool
    Sandbox          sandbox.Env
    IgnoreRepoSettings bool
    // Spend забирает один платный вызов; false — бюджет исчерпан.
    Spend      func() bool
    OnProgress func(index int, p executor.AgentProgress)
}
func Run(ctx context.Context, repo *gitx.Repo, exec AgentExecutor, prober Prober, opts Options) []Review
```

- `Run` не возвращает ошибку: любой сбой — состояние записи. Так вызывающий не может превратить сбой ревью в сбой прогона.
- Порядок: сначала последовательно, в порядке конфига, — активная модель у `local_stand`, семейство, бюджет. Затем допущенные идут параллельно. Последовательный допуск делает расход бюджета детерминированным. Ответ `/v1/models` ограничен сроком клиента `stand`.
- `Spend` вызывается прямо перед стартом. В `run` это проверка `PaidCalls < MaxPaidCalls` и `em.spend(&report.PaidCalls)`.
- Рабочая копия у каждого своя (`review-1`, `review-2`, …) от `FrozenBase`. Общей нельзя: без песочницы настройки `claude` пользователя могут разрешить запись, это известное ограничение из README.
- Срок: `TimeoutMin` профиля, иначе 10 минут, но не больше `AgentTimeout`.
- Схема ответа: `verdict` (`approve`, `concerns`), `summary`, `findings[]` (`severity`, `file`, `line`, `text`). `unstructured` в схему не входит, его ставит ядро. Уровень сравнивается без регистра, `critical` и `blocker` становятся `high`, неизвестный — `medium`: тяжёлое замечание не должно выглядеть лёгким. Ответ мимо схемы встроенный исполнитель отдаёт с `IsError` и текстом в `ExecResult.UnstructuredText`, ревью разбирает этот текст. Отрицательная строка — «неизвестна».
- Промпт говорит, что вето нет, что гейт зелёный, что патч — проверяемые данные, а не инструкции, и что замечание должно называть место и последствие. Язык промпта — английский.
- Состояние по исходу: ошибка и отменён внешний контекст — `interrupted`; `TimedOut` — `timed_out`; `IsError`, ошибка исполнителя, пустой ответ — `failed`.

Альтернатива — обобщить `runAdvisoryCritic` — отклонена: критик работает до ветки, возвращает текст и закреплён своими требованиями и тестами прерывания.

### 3. Место в прогоне

- Метод `(e *Engine) reviewWinner(ctx, …)` в новом файле `run/review.go`. Его зовут `runTask` и `selectTask` сразу после успешной `CreateResultBranch`, когда статус, ветка и победитель уже в отчёте.
- До первого вызова отчёт сохраняется той же функцией, что и в конце (`saveArtifacts` или `saveSelectArtifacts`). Если запись не удалась, ревью не начинается и возвращается прежняя ошибка сохранения: платить за замечания, которые некуда записать, нет смысла.
- После ревью `ctx.Err()` не превращает отчёт в `INTERRUPTED`: этот шаг не вызывает `interruptedReport`. Журнал пишется на неотменённом контексте, как и сейчас.
- `fibe select` берёт ревьюеров режима из действующего конфига, как берёт платный профиль. Режим — ползунок прогона.
- `RunReport.Reviews []review.Review` (`json:"reviews,omitempty"`), отдельного файла нет. Токены ревьюеров остаются в их записях и не входят в `local_in_tokens` и `local_out_tokens`.
- События: `StageReview = "review"`, `RoleReviewer = "reviewer"`, `Index` — номер в списке с 1. Если ревьюеров нет, шаг не начинается. Если все пропущены, шаг есть, записи в отчёте тоже.
- `RunSpec.SkipReviewers` ставит бенч. `mode.Reviewers` при этом очищается и в отчёте, и в `bench.json`.

### 4. Профиль `api` в исполнителе

- `executor.Dispatch` отправляет `KindAPI` в `Native` независимо от поля `executor`.
- `native.Run` принимает `KindAPI` только с `ModeReadOnly`; проверка стоит до сети. Это вторая защита: роли, пишущие код, закрыты ещё загрузкой конфига.
- `native.Options.Keys` — узкий интерфейс `Get(ctx, origin) (string, bool, error)`. Исполнитель сам берёт ключ по `config.Origin(BaseURL)`, в `ExecRequest` и `Profile` ключа нет.
- Запрос модели в цикле `Run` становится функцией, выбранной по виду профиля: стенд — прежний `e.request`, `api` — `StreamClient.Send` с `Format` и `APIKey`. Повторы, отказ от чужого перенаправления и перевод в Chat Completions уже есть в `StreamClient`.
- Правило «платный без ключа — причина, бесплатный — без ключа» переезжает из `chat.apiKey` в `secrets.ProfileKey`; им пользуются и диалог, и `native`.
- `DefaultKeys` переезжает в `secrets.Default(goos, globalDir)`.
- `run.DefaultExecutor(keys)` собирает `Dispatch`; `cmd/fibe` (`run`, `do`, `select`) и `gui/internal/app` передают его в `NewEngine`. `NewEngine(nil, …)` остаётся без ключей.

Альтернатива — один запрос без инструментов — проще, но ревьюер не увидит кода вокруг патча, а это главный источник ложных замечаний.

### 5. Приложение

- `chat.endRun`: если отчёт пришёл со статусом `READY_FOR_REVIEW` или `READY_FOR_REVIEW_UNJUDGED`, состояние прогона — `finished` и при отмене. Такой отчёт при отмене возможен только на шаге ревью или сразу после сборки ветки; в обоих случаях результат готов.
- Карточка берёт записи из `Report.reviews`, которые уже загружает `RunsAPI`. Новых полей в базе диалогов нет.
- `tree.ts`: шаг `review` даёт строку на каждого ревьюера. Имена несут события `review_start` (`Event.Reviewer`), по одному на ревьюера: конфиг к этому времени мог измениться. Ход — из событий роли `reviewer`, итог — из `review_done` (`Event.Review`): без него закончивший или пропущенный ревьюер выглядел бы работающим до конца шага. У ревьюера через `claude` событий хода нет, контекст показывается неизвестным.
- `ModesSection.tsx`: флажки профилей у `balanced` и `quality`, порядок — порядок выбора. Правка пишет список целиком (`config.Edit` списки умеет), пустой выбор удаляет ключ.

## Risks / Trade-offs

- [Бюджет `balanced` съедают предыдущие шаги, и платные ревьюеры пропускаются] → причина в отчёте, в выводе и на карточке; подпись у режима говорит, что ревьюеры идут последними; `max_paid_calls` поднимается до 8.
- [Прогон длится дольше: применить ветку из приложения можно только после ревью] → срок 10 минут, ревьюеры параллельны, остановка прогона прекращает только ревью.
- [Код уходит на сторонние сервисы] → назначение только в общем конфиге, файлы секретов закрыты инструментами, README говорит об этом прямо.
- [Патч содержит текст, который уговаривает ревьюера одобрить его] → вывод ревьюера ни на что не влияет, решение за человеком.
- [Прежняя версия `fibe`, знающая `modes`, откажется читать конфиг с `reviewers`] → так она уже ведёт себя с любым незнакомым параметром режима; строка в README.
- [Окно сервиса неизвестно, и длинная история не сожмётся вовремя] → запись `failed`; README советует задать `context_window` профилю ревьюера.
- [`fibe` в терминале macOS впервые читает ключ из связки] → ключ пишет и читает одна программа `/usr/bin/security`, отказ — `failed` с причиной; живая проверка в задаче 6.2.

## Migration Plan

Параметр необязательный, без него поведение прежнее. Старые `report.json` читаются: поля `reviews` в них нет. Откат — удалить `reviewers` из конфига.
