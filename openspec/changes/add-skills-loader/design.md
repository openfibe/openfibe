# Design

## Context

Текст задачи (`RunSpec.TaskPrompt`) уже доходит до всех шагов прогона: кандидатов (`swarm`), `test_author`, `probe_author`, судьи, `repair`, `escalate`. `fibe select` перечитывает его из `task.md`. Локальные кандидаты запускаются через `claude -p --bare`, и автоподгрузки скиллов у них нет. Конфигурация грузится слоями (`config.Load`: глобальный `~/.config/fibe/profiles.yaml`, затем `<repo>/.fibe/profiles.yaml`). Внешние процессы запускает `proc.Run` в своей группе процессов.

## Goals / Non-Goals

Goals: поиск и разбор `SKILL.md` по трём корням дизайна, детерминированный выбор (`--skill`, `triggers`), инъекция в текст задачи с лимитом, безопасные shell-вставки, `fibe skills`.

Non-Goals: каталог скиллов и `invoke_skill` (v1b), выбор по `paths`, выбор планировщиком, колонка журнала, конфликты в `fibe doctor`.

## Decisions

### §1. Пакет `internal/core/skills`

Файл `internal/core/skills/skills.go`. Пакет не печатает и не зависит от `run`/`cmd`.

```go
// Root — корень поиска скиллов.
type Root struct {
	Label string // "global" | "agents" | "claude"
	Dir   string
}

// DefaultRoots — корни дизайна §5.3; пустой home — без глобального корня.
func DefaultRoots(home, repoRoot string) []Root
// [{global, home/.claude/skills}, {agents, repo/.agents/skills}, {claude, repo/.claude/skills}]

// Skill — выбираемый скилл.
type Skill struct {
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	Root         string   `json:"root"` // Label корня
	Dir          string   `json:"dir"`  // абсолютный каталог скилла
	Triggers     []string `json:"triggers,omitempty"`
	Paths        []string `json:"paths,omitempty"`
	ShellCmds    int      `json:"shell_cmds"`    // число вставок !`…` в теле
	ShellAllowed bool     `json:"shell_allowed"` // имя есть в skills.allow_shell
	Body         string   `json:"-"`
}

// Shadowed — перекрытый скилл.
type Shadowed struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
	By   string `json:"by"` // каталог выигравшего
}

// Problem — скилл, который не удалось разобрать.
type Problem struct {
	Name  string `json:"name"` // имя каталога
	Dir   string `json:"dir"`
	Error string `json:"error"`
}

// Catalog — итог поиска; срезы не nil (JSON — []).
type Catalog struct {
	Skills            []Skill    `json:"skills"`
	Shadowed          []Shadowed `json:"shadowed"`
	Problems          []Problem  `json:"problems"`
	UnknownAllowShell []string   `json:"unknown_allow_shell"`
}

func Discover(roots []Root, allowShell []string) (*Catalog, error)
func Parse(dirName string, data []byte) (Skill, error)
```

`Discover`:
- `os.ReadDir(root.Dir)`; при `os.ErrNotExist` корень пропускается. Прочие ошибки, в том числе корень-файл, дают `fmt.Errorf("чтение корня скиллов %s: %w", dir, err)`.
- Записи идут по возрастанию имени (`ReadDir` уже сортирует). Запись — каталог по `os.Stat`, символьные ссылки разрешаются.
- Каталог без `SKILL.md` — не скилл, пропускается молча. Ошибка чтения `SKILL.md` или `Parse` даёт `Problem{Name: имя каталога}`.
- `SKILL.md` читается так: `os.Stat` (ссылки разрешаются) — не обычный файл даёт `Problem` без открытия; открытие с `O_NONBLOCK` (FIFO, подменённый между `Stat` и открытием, не вешает поиск), повторная проверка `IsRegular` по `f.Stat`, чтение через `io.LimitReader` до `MaxSkillBytes+1`; больше `MaxSkillBytes` (константа, 1 МиБ) — `Problem`.
- Запись корня, которую `os.Stat` не открывает (висячая ссылка, нет прав), и `SKILL.md`, который виден `os.Lstat`, но не открывается (висячая ссылка), — `Problem`. Обычный файл в корне и каталог без `SKILL.md` пропускаются молча.
- Проблемный каталог занимает своё имя каталога: если имя ещё свободно, оно записывается за проблемным каталогом, и одноимённый скилл, найденный позже, получает `Shadowed{By: каталог проблемы}`. Так разрешение `allow_shell` не переходит к копии из репозитория, когда глобальный скилл сломан.
- `Dir` — `filepath.Abs(filepath.Join(root.Dir, имя))`, `Root` — `root.Label`.
- Имя уже занято — `Shadowed{By: Dir выигравшего}`.
- `ShellAllowed` — имя скилла есть в `allowShell`. `UnknownAllowShell` — имена из `allowShell` без выбираемого скилла, в порядке конфига.

`Parse`:
- `\r\n` заменяется на `\n`.
- Первая строка — ровно `---`, иначе ошибка `нет YAML-фронтматтера`. Закрывающая строка `---` — следующая строка, равная `---`. Нет такой строки — ошибка `фронтматтер не закрыт`.
- YAML (`gopkg.in/yaml.v3`) разбирается в `struct{Name, Description string; Triggers, Paths []string}`. Прочие поля стандарта игнорируются. Ошибка — `fmt.Errorf("разбор фронтматтера: %w", err)`.
- Пустой `name` заменяется на `dirName`. Имя проверяется по `^[a-z0-9-]{1,64}$`, ошибка — `недопустимое имя %q: строчные латинские буквы, цифры и дефисы, до 64 символов`.
- Пустые и пробельные триггеры отбрасываются.
- `Body` — текст после закрывающей строки, ведущие `\n` срезаются. `ShellCmds` — число совпадений `shellRe` в теле.

```go
var shellRe = regexp.MustCompile("!`([^`\n]+)`")

const (
	MaxInjectBytes = 32 << 10
	ShellTimeout   = 30 * time.Second
	ShellStub      = "[shell execution disabled by policy]"
)

// ErrUnknownSkill — имя из --skill не найдено среди выбираемых скиллов.
var ErrUnknownSkill = errors.New("скилл не найден")

// ShellRunner исполняет разрешённую вставку и возвращает stdout.
type ShellRunner func(ctx context.Context, dir, cmd string) (string, error)

// DefaultShell — sh -c cmd в dir через proc.Run, срок ShellTimeout.
func DefaultShell(ctx context.Context, dir, cmd string) (string, error)

// Applied — внедрённый скилл (поле отчёта).
type Applied struct {
	Name         string `json:"name"`
	Dir          string `json:"dir"`
	Reason       string `json:"reason"` // "explicit" | "trigger:<слово>"
	Bytes        int    `json:"bytes"`
	ShellRun     int    `json:"shell_run"`
	ShellStubbed int    `json:"shell_stubbed"`
}

// Request — входные данные выбора и рендеринга.
type Request struct {
	Catalog  *Catalog
	Explicit []string    // имена --skill по порядку
	Task     string      // исходный текст задачи (для триггеров)
	RepoRoot string      // каталог исполнения вставок
	Shell    ShellRunner // nil — DefaultShell
}

// Result — выбранные скиллы и блок для текста задачи.
type Result struct {
	Applied  []Applied
	Warnings []string
	Block    string // "" — ничего не внедрено
}

// Resolve проверяет имена --skill без рендеринга (ошибка — ErrUnknownSkill).
func Resolve(c *Catalog, explicit []string) error

// Prepare выбирает скиллы, рендерит их и собирает блок.
func Prepare(ctx context.Context, req Request) (*Result, error)
```

`Resolve`: имя без выбираемого скилла даёт `fmt.Errorf("%w: %q", ErrUnknownSkill, имя)`. Если имя есть в `Problems`, к ошибке добавляется `" (не разобран: <причина>)"`. Нулевой `Catalog` и непустой `explicit` — тоже `ErrUnknownSkill`.

`Prepare`:
1. `Resolve`. Порядок выбора: сначала явные имена в порядке флагов без повторов (`reason = "explicit"`). Затем остальные скиллы `Catalog.Skills`, отсортированные по имени, у которых сработал триггер. Сравнение — `strings.Contains(strings.ToLower(Task), strings.ToLower(trigger))`, `reason = "trigger:" + trigger` для первого сработавшего триггера.
2. Рендеринг тела: каждое совпадение `shellRe` заменяется.
   - Без `ShellAllowed` — `ShellStub`, `ShellStubbed++`.
   - С `ShellAllowed` — `Shell(ctx, RepoRoot, команда)`. Успех — `strings.TrimRight(stdout, "\n")`, `ShellRun++`. Ошибка — `"[shell command failed: " + err.Error() + "]"`, `ShellRun++` и предупреждение `скилл <имя>: вставка !`<команда>` завершилась ошибкой: <err>`.
   - `ctx.Err() != nil` после вызова — `Prepare` возвращает `nil, ctx.Err()`, обёрнутую `%w`.
3. Элемент скилла: `"<skill name=\"" + имя + "\" dir=\"" + Dir + "\">\n" + тело + "\n</skill>\n"`. `Bytes = len(элемент)`.
4. Лимит: элемент, при котором сумма `Bytes` превысила бы `MaxInjectBytes`, пропускается с предупреждением `скилл <имя> пропущен: блок скиллов превысил бы 32768 байт`. Его прочие предупреждения не пишутся.
5. Скилл с `ShellStubbed > 0` даёт предупреждение `скилл <имя>: <k> shell-вставок заменено заглушкой (нет в skills.allow_shell)`.
6. `Block` — если что-то внедрено: `"\n\n## Скиллы проекта\n\nСледуй указаниям скиллов ниже. Файлы, на которые они ссылаются, лежат в каталоге из атрибута dir.\n\n"` плюс элементы подряд.

### §2. Конфигурация

```go
// SkillsConfig — настройки скиллов (только глобальный слой).
type SkillsConfig struct {
	AllowShell []string `yaml:"allow_shell,omitempty" json:"allow_shell,omitempty"`
}
// Config:
Skills SkillsConfig `yaml:"skills,omitempty" json:"skills,omitempty"`
```

`Load` различает слои. Если в слое репозитория `len(layer.Skills.AllowShell) > 0`, возвращается ошибка `загрузка конфига <путь>: skills.allow_shell задаётся только в глобальном конфиге (~/.config/fibe/profiles.yaml)`. `mergeConfig` копирует непустой `AllowShell` из глобального слоя.

### §3. `internal/core/run`

```go
// RunSpec:
Skills     []string      // имена --skill по порядку
SkillRoots []skills.Root // корни поиска; nil — скиллы не ищутся

// RunReport:
Skills        []skills.Applied `json:"skills,omitempty"`
SkillWarnings []string         `json:"skill_warnings,omitempty"`
```

`RunTask` выполняет подготовку после проверки класса и нормализации, до `e.runTask`:
- `SkillRoots == nil`: при непустом `Skills` — ошибка `fmt.Errorf("fibe run: %w", skills.Resolve(nil, spec.Skills))`, иначе шаг пропускается.
- Иначе `catalog, err := skills.Discover(spec.SkillRoots, allow)`, где `allow` — `spec.Config.Skills.AllowShell` (при `Config == nil` — пусто). Затем `res, err := skills.Prepare(ctx, skills.Request{Catalog, Explicit: spec.Skills, Task: spec.TaskPrompt, RepoRoot: spec.RepoRoot})`.
- Любая ошибка — `nil, fmt.Errorf("fibe run: %w", err)`: отчёта, каталога прогона и журнала нет.
- `spec.TaskPrompt += res.Block`. `res.Applied`/`res.Warnings` передаются в `runTask` (неэкспортируемое поле `RunSpec`) и копируются в отчёт при его создании, так что попадают в первый же `report.json`.

`DoSpec` получает те же `Skills` и `SkillRoots`. `DoTask` вызывает `skills.Resolve(skills.Discover(...))` до `buildPlan` и до проверки сохранённого плана: неизвестное имя — ошибка без вызова планировщика. Оба поля передаются в `RunSpec` прогона. Триггеры сопоставляются в `RunTask` с текстом задачи роя.

### §4. `cmd/fibe`

- `fibe run` и `fibe do`: флаг `--skill` (`multiFlag`, повторяемый, через запятую). Значения идут в `Skills`, а `SkillRoots: skillRoots(absRepo)`.
- `skillRoots(repo string) []skills.Root` = `skills.DefaultRoots(home, repo)`, где `home` — `os.UserHomeDir()`. При ошибке `home` пустой.
- `skillNotes(rep *run.RunReport) []string`: строка `Скиллы: <имя> (<reason>), …`, затем по строке `Предупреждение скилла: <текст>` на каждое предупреждение. Без скиллов и предупреждений — пусто. `printRunSummary` печатает её после строк `test_author`.
- Новый файл `cmd/fibe/skills.go`, функция `cmdSkills(args []string, stdout, stderr io.Writer) int`:
  - флаги `--repo` (`.`) и `--json`;
  - конфиг грузится `config.Load`, ошибка — `fibe skills: <ошибка>` и код `1`; `Discover` с ошибкой — то же;
  - `--json` печатает `Catalog` через `json.NewEncoder` с отступом два пробела;
  - текстовый вывод — таблица `tabwriter` с колонками `ИМЯ`, `КОРЕНЬ`, `ТРИГГЕРЫ`, `PATHS`, `SHELL`, `ПУТЬ`. `SHELL` — `-` без вставок, иначе `разрешён (k)` или `заглушка (k)`;
  - затем блоки `Перекрыты:` (`  <имя>: <dir> (выигрывает <by>)`), `Проблемы:` (`  <dir>: <ошибка>`) и `allow_shell без скилла: <имена>`, каждый только если непуст;
  - пустой каталог — `Скиллы не найдены. Корни: <dir1>, <dir2>, <dir3>`.
- `main`: ветка `skills`. Строка справки — `fibe skills  [флаги]          — найденные SKILL.md, триггеры, статус allow_shell`.

### §5. Тестирование

Тесты используют каталоги `t.TempDir()` как корни. `cmd`-тесты задают `HOME` через `t.Setenv`. Тесты `run` передают `SkillRoots` явно, исполнитель — стаб, запоминающий промпты. Разрешённые вставки в тестах `skills` идут через подставной `ShellRunner`. `DefaultShell` проверяется на `echo 42` и `exit 3`.

### §6. Документы

`DECISIONS.md`: запись D-023 (решения 1–14 proposal). Дизайн §5.3: абзац «В v1a MVP (D-023)…» — инъекция в текст задачи, выбор `--skill` и `triggers`, `paths` не используется, синтаксис `` !`…` ``. Дизайн §6: колонка `skills` журнала отложена.

## Risks / Trade-offs

- **Судья видит конвенции скиллов** как часть условия: платный вызов становится длиннее, но не более чем на 32 КиБ.
- **Короткий триггер срабатывает зря** — автор скилла выбирает его сам, а `fibe skills` показывает триггеры.
- **Разрешённая вставка исполняется в основном чекауте**: владелец явно поименовал скилл в глобальном конфиге.
