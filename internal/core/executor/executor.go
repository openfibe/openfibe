// Package executor определяет единый интерфейс Executor для v1a (CLIExecutor)
// и будущего v1b (NativeExecutor), а также реализацию поверх claude -p.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"os"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Mode ограничивает набор инструментов запускаемого агента.
type Mode string

const (
	ModeImplement Mode = "implement"
	ModeReadOnly  Mode = "readonly"
	ModeTestOnly  Mode = "test_only"
)

// SkillRef — элемент каталога скиллов, доступных агенту по вызову:
// имя и описание видны модели, тело отдаётся инструментом invoke_skill.
type SkillRef struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Body        string `json:"-"`
}

// ExecRequest описывает единый запрос на запуск агента (общий контракт для CLI и Native).
type ExecRequest struct {
	IsolatedReview bool // один ответ без доступа к инструментам и проекту
	RequireModel   bool // обязательное ревью требует независимого подтверждения модели
	WorkDir        string
	Prompt         string
	SystemAppend   string
	Profile        config.Profile
	Mode           Mode
	JSONSchema     string
	Timeout        time.Duration
	// Skills — каталог скиллов прогона; использует только NativeExecutor.
	Skills []SkillRef
	// Sandbox — среда исполнения кода кандидата (design add-sandbox §6, §8);
	// nil — машина пользователя.
	Sandbox sandbox.Env
	// IgnoreRepoSettings — не читать настройки репозитория claude (design
	// sandbox-repo-trust §4): хуки .claude/settings.json и серверы .mcp.json
	// чужого репозитория не исполняются на машине.
	IgnoreRepoSettings bool
	// OnProgress получает ход агента (add-gui, design §5.1); nil — никому не нужен.
	// Зовут NativeExecutor и исполнитель codex, из своих горутин.
	OnProgress func(AgentProgress)
	// Toolchain — набор инструментов проекта: команды и окружение terminal
	// встроенного исполнителя (swarm-any-language); nil — набор go.
	Toolchain *toolchain.Toolchain
	// CheckDuration — сколько проверка проекта шла на базе прогона; 0 — неизвестно.
	// NativeExecutor предупреждает агента, если она не укладывается в срок команды
	// terminal (prefer-swarm-for-code).
	CheckDuration time.Duration
	// Queue — очередь команд проекта (serial-commands): NativeExecutor ждёт её
	// перед командой набора в terminal; nil — очереди нет.
	Queue *Queue
	// UsageSink — приёмник наблюдений расхода попыток (complete-token-accounting):
	// исполнитель фиксирует намерение отправки, подтверждает её на границе
	// транспорта и извлекает usage до разбора содержимого; nil — учёт не ведётся.
	UsageSink UsageSink
	// UsageOwner и UsageRole — владелец и роль попыток для приёмника; пустые —
	// исполнитель подставляет свои умолчания.
	UsageOwner string
	UsageRole  string
}

// AgentProgress — шаг агента: начало инструмента или, при пустом Tool, ответ модели.
type AgentProgress struct {
	Tool          string
	Target        string // путь, шаблон или команда
	Waiting       bool   // команда ждёт очереди команд проекта
	ContextUsed   int    // вход последнего ответа вместе с кэшем и его выход
	Window        int
	InputTokens   int // за весь запуск
	OutputTokens  int
	Condensations int
}

// ExecResult содержит нормализованный результат работы агента.
type ExecResult struct {
	ResponseModel string        `json:"-"` // только метаданные транспорта
	AccessDenied  bool          `json:"-"`
	ExitCode      int           `json:"exit_code"`
	TimedOut      bool          `json:"timed_out"`
	Duration      time.Duration `json:"duration"`
	RawOutput     []byte        `json:"-"`
	// FullOutput — полный транскрипт без сжатия истории; заполняется исполнителем
	// native только при срабатывании порога сжатия, иначе пуст (add-full-transcript).
	FullOutput       []byte          `json:"-"`
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	ResultText       string          `json:"result_text,omitempty"`
	// UnstructuredText — последний текст модели, которая при заданной схеме так и
	// не дала ответа по ней; ставит native вместе с IsError (advisory-reviewers §4).
	UnstructuredText string `json:"-"`
	Turns            int    `json:"turns"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	IsError          bool   `json:"is_error"`
	// SkillsInvoked — имена скиллов, загруженных агентом через invoke_skill,
	// в порядке первого вызова (пусто — поле отсутствует).
	SkillsInvoked []string `json:"skills_invoked,omitempty"`
}

// Executor — граница между ядром OpenFibe и конкретным агентным циклом.
type Executor interface {
	Run(ctx context.Context, req ExecRequest) (ExecResult, error)
}

// CLIExecutor запускает агентов через claude -p (локальный стенд через --bare
// и подписочный Claude через --setting-sources project,local).
type CLIExecutor struct {
	Binary      string
	GracePeriod time.Duration
}

// NewCLIExecutor создаёт CLIExecutor с бинарником claude по умолчанию.
func NewCLIExecutor(binary string) *CLIExecutor {
	if binary == "" {
		binary = "claude"
	}
	return &CLIExecutor{
		Binary:      binary,
		GracePeriod: proc.DefaultGracePeriod,
	}
}

type claudeEnvelope struct {
	ModelUsage       map[string]json.RawMessage `json:"modelUsage"`
	Result           string                     `json:"result"`
	StructuredOutput json.RawMessage            `json:"structured_output"`
	NumTurns         int                        `json:"num_turns"`
	IsError          bool                       `json:"is_error"`
	Usage            struct {
		InputTokens              int `json:"input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		OutputTokens             int `json:"output_tokens"`
	} `json:"usage"`
}

// Run запускает claude -p в req.WorkDir с нужными флагами, окружением и таймаутом.
func (e *CLIExecutor) Run(ctx context.Context, req ExecRequest) (ExecResult, error) {
	// Без адреса стенда claude ушёл бы на сервер Anthropic: отказ до сборки
	// аргументов, процесс не запускается (design local-lane-edges §3).
	if req.Profile.Kind == config.KindLocalStand && strings.TrimSpace(req.Profile.BaseURL) == "" {
		return ExecResult{}, fmt.Errorf("cli executor: profile has no base_url")
	}
	runCtx := ctx
	var cancel context.CancelFunc
	timeout := req.Timeout
	if timeout <= 0 && req.Profile.TimeoutMin > 0 {
		timeout = time.Duration(req.Profile.TimeoutMin) * time.Minute
	}
	if timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	if session := scheduler.From(ctx); session != nil && req.Profile.Kind == config.KindLocalStand && req.Profile.Lane != config.LanePaid {
		addr, stop, err := session.Proxy(runCtx, req.Profile, req.UsageRole)
		if err != nil {
			return ExecResult{}, fmt.Errorf("start cli proxy: %w", err)
		}
		defer stop()
		req.Profile.BaseURL = addr
	}
	bin := e.Binary
	if req.Profile.Program != "" {
		bin = req.Profile.Program
	}

	args, env := e.buildInvocation(req)

	// Песочница или игнор настроек репозитория: git, который запускает claude,
	// не исполняет программы рабочей копии (design own-git-config §2).
	if req.Sandbox != nil || req.IgnoreRepoSettings {
		guarded, gErr := gitx.GuardEnv(ctx, req.WorkDir, env)
		if gErr != nil {
			return ExecResult{}, fmt.Errorf("prepare git settings for %s: %w", bin, gErr)
		}
		env = guarded
	}

	// Учёт попыток CLI (complete-token-accounting): намерение фиксируется до
	// запуска, отправка подтверждается запуском процесса, usage итога CLI
	// сохраняется как подтверждённый; скрытые обращения помечены неточностью.
	var att Attempt
	sink := req.UsageSink
	if sink != nil {
		band := BandFree
		if req.Profile.Lane == config.LanePaid {
			band = BandPaid
		}
		att = sink.Plan(orDefault(req.UsageOwner, "cli"), orDefault(req.UsageRole, "candidate"), AttemptModel(req.Profile), band)
	}

	started := false
	pr, err := proc.RunObserved(runCtx, req.WorkDir, env, []byte(req.Prompt), e.GracePeriod, nil, func() {
		started = true
		if sink != nil {
			sink.ConfirmSent(att)
		}
	}, bin, args...)
	if sink != nil && !started {
		sink.Cancel(att)
		sink = nil
	}
	res := ExecResult{
		ExitCode:  pr.ExitCode,
		TimedOut:  pr.TimedOut,
		Duration:  pr.Duration,
		RawOutput: pr.Stdout,
	}

	var envOut claudeEnvelope
	parsed := len(pr.Stdout) > 0 && json.Unmarshal(pr.Stdout, &envOut) == nil
	if parsed {
		if len(envOut.ModelUsage) == 1 {
			for model := range envOut.ModelUsage {
				res.ResponseModel = model
			}
		}
		res.ResultText = envOut.Result
		res.StructuredOutput = envOut.StructuredOutput
		res.Turns = envOut.NumTurns
		res.IsError = envOut.IsError
	}
	// Расход берётся из usage независимо от содержимого ответа: неразобранный
	// result не обнуляет оплаченные токены.
	if f := ClaudeFields(pr.Stdout); f.InputTokens != nil || f.OutputTokens != nil {
		if f.InputTokens != nil {
			res.InputTokens = *f.InputTokens
		}
		if f.OutputTokens != nil {
			res.OutputTokens = *f.OutputTokens
		}
	}
	if sink != nil && att.ID != "" {
		recordCLIUsage(sink, att, parsed, envOut, pr, err)
	}

	if pr.TimedOut {
		return res, nil
	}
	if err != nil {
		// Отмена контекста важнее кода выхода: агент, вышедший по SIGTERM,
		// не должен превращаться в «результат агента».
		if errors.Is(err, context.Canceled) {
			return res, fmt.Errorf("agent %s interrupted: %w", bin, err)
		}
		// Ненулевой exit code процесса возвращаем в ExecResult, системную ошибку — только если запуск не удался.
		if pr.ExitCode > 0 {
			return res, nil
		}
		return res, fmt.Errorf("run %s: %w (%s)", bin, err, strings.TrimSpace(string(pr.Stderr)))
	}
	return res, nil
}

// orDefault — первое непустое значение.
func orDefault(v, def string) string {
	if v != "" {
		return v
	}
	return def
}

// recordCLIUsage закрывает попытку CLI-итогом: подтверждённый итог учитывается
// однократно, скрытые обращения делают счётчики неточными, исход — пропуском.
func recordCLIUsage(sink UsageSink, att Attempt, parsed bool, envOut claudeEnvelope, pr proc.Result, err error) {
	sink.Observe(att, Observation{EventID: "cli-result", Version: 1, Semantics: UsageSnapshot, Inexact: true, Usage: ClaudeFields(pr.Stdout)})
	defer sink.Finish(att)
	switch {
	case pr.TimedOut:
		sink.NoteGap(att, GapTimedOut)
	case err != nil && errors.Is(err, context.Canceled):
		sink.NoteGap(att, GapCancelled)
	case err != nil || envOut.IsError || pr.ExitCode > 0:
		sink.NoteGap(att, GapAPIError)
	case !parsed:
		sink.NoteGap(att, GapStreamBroken)
	}
}

// Имена файлов секретов для правил claude — те же, что у isSecret встроенного исполнителя.
var secretFilePatterns = []string{".env", ".env.*", "*.pem", "*.key", "id_rsa*", "id_ed25519*", "id_ecdsa*"}

// standBlankEnv — переменные claude, которые уводят запросы к другому провайдеру
// или несут учётные данные пользователя (design local-lane-stays-local §1).
// На локальном стенде они пустые: и в окружении, и во флаге --settings.
var standBlankEnv = []string{
	"ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_CUSTOM_HEADERS",
	"ANTHROPIC_UNIX_SOCKET",
	"CLAUDE_CODE_USE_BEDROCK",
	"CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_USE_MANTLE",
	"CLAUDE_CODE_USE_ANTHROPIC_AWS",
	"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
	"CLAUDE_CODE_USE_GATEWAY",
	"CLAUDE_CODE_HOST_CREDS_FILE",
}

// secretDenyRules — запреты чтения и правки файлов секретов. «//» — корень файловой
// системы: копия кандидата лежит внутри репозитория пользователя, и его .env — выше неё.
func secretDenyRules() []string {
	rules := make([]string, 0, 2*len(secretFilePatterns))
	for _, name := range secretFilePatterns {
		rules = append(rules, "Read(//**/"+name+")", "Edit(//**/"+name+")")
	}
	return rules
}

func (e *CLIExecutor) buildInvocation(req ExecRequest) ([]string, []string) {
	args := []string{"-p"}
	env := append([]string{}, os.Environ()...)
	// Агент работает в рабочей копии: git и go не поднимаются в репозиторий
	// пользователя (design workspace-boundaries §2).
	env = append(env, sandbox.HostEnv(req.WorkDir)...)
	env = append(env, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")

	// Карта настроек для единого флага --settings: разделы env и sandbox.
	settings := map[string]any{}

	if req.Profile.Kind == config.KindLocalStand {
		model := req.Profile.Model
		args = append(args, "--bare")
		// --bare не читает хуки и .mcp.json, но применяет env из .claude/settings.json
		// репозитория; в песочнице список источников пуст: настройки репозитория
		// и разрешения пользователя не действуют.
		if req.Sandbox != nil || req.IgnoreRepoSettings {
			args = append(args, "--setting-sources", "")
		}
		args = append(args, "--model", model)
		maxCtx := req.Profile.ContextWindow
		if maxCtx <= 0 {
			maxCtx = 600000
		}
		// Адрес стенда и чужие учётные данные задаются один раз и идут и в окружение
		// процесса, и во флаг --settings: настройки claude накладываются поверх
		// окружения (design local-lane-stays-local §1). HOST-переменные гасят
		// сохранённый вход в шлюз, он сильнее адреса стенда (design
		// local-lane-edges §2).
		pairs := [][2]string{
			{"ANTHROPIC_BASE_URL", strings.TrimRight(req.Profile.BaseURL, "/")},
			{"ANTHROPIC_API_KEY", "local"},
			{"ANTHROPIC_MODEL", model},
			{"ANTHROPIC_DEFAULT_OPUS_MODEL", model},
			{"ANTHROPIC_DEFAULT_SONNET_MODEL", model},
			{"ANTHROPIC_DEFAULT_HAIKU_MODEL", model},
			{"CLAUDE_CODE_SUBAGENT_MODEL", model},
			{"CLAUDE_CODE_MAX_CONTEXT_TOKENS", fmt.Sprintf("%d", maxCtx)},
			{"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "1"},
		}
		for _, name := range standBlankEnv {
			pairs = append(pairs, [2]string{name, ""})
		}
		settingsEnv := make(map[string]string, len(pairs))
		for _, p := range pairs {
			env = append(env, p[0]+"="+p[1])
			settingsEnv[p[0]] = p[1]
		}
		settings["env"] = settingsEnv
	} else {
		model := req.Profile.Model
		if model == "" {
			model = "sonnet"
		}
		// В песочнице источники настроек пусты: хуки и .mcp.json репозитория
		// не исполняются (design sandbox-repo-trust §4).
		sources := "project,local"
		if req.Sandbox != nil || req.IgnoreRepoSettings {
			sources = ""
		}
		args = append(args, "--setting-sources", sources, "--model", model)
		if req.Profile.Effort != "" {
			args = append(args, "--effort", req.Profile.Effort)
		}
	}

	args = append(args, "--output-format", "json")
	if req.JSONSchema != "" {
		args = append(args, "--json-schema", req.JSONSchema)
	}
	if req.SystemAppend != "" {
		args = append(args, "--append-system-prompt", req.SystemAppend)
	}

	// Агент чтения без авто-разрешений Bash: с sandbox.enabled в настройках
	// claude исполнял бы любую команду без вопроса. Флаг — до --allowedTools.
	if req.Mode == ModeReadOnly {
		settings["sandbox"] = map[string]bool{"autoAllowBashIfSandboxed": false}
	}
	if len(settings) > 0 {
		settingsJSON, _ := json.Marshal(settings)
		args = append(args, "--settings", string(settingsJSON))
	}

	// git diff заранее не разрешается: с --output он пишет файл по любому пути. Читающий
	// git diff claude пропускает сам, проверяя флаги (design cli-git-diff-output §1).
	switch req.Mode {
	case ModeReadOnly:
		// Без явного режима действует defaultMode из настроек пользователя:
		// с bypassPermissions агент чтения пишет файлы куда угодно (design cli-readonly-mode).
		args = append(args,
			"--permission-mode", "default",
			"--allowedTools",
			"Read", "Grep", "Glob",
			"Bash(git status*)", "Bash(ls *)", "Bash(cat *)",
			"--disallowedTools",
			"Edit", "Write", "NotebookEdit",
			"Bash(git commit*)", "Bash(git push*)", "Bash(git checkout*)", "Bash(git reset*)",
		)
		args = append(args, secretDenyRules()...)
	default:
		// В пишущих режимах при заданной песочнице не разрешаются инструменты,
		// исполняющие программы или пишущие файл по произвольному пути: go и
		// find -exec исполняют код кандидата, rg --pre исполняет программу,
		// sed -n 'w путь' и gofmt -cpuprofile путь пишут файл по любому пути
		// (design add-sandbox §8). Режим только чтения не меняется.
		denied := []string{
			"Bash(git commit*)", "Bash(git push*)", "Bash(git checkout*)",
			"Bash(git reset*)", "Bash(git stash*)", "Bash(git switch*)", "Bash(git clean*)",
		}
		var allowed []string
		if req.Sandbox == nil {
			allowed = []string{
				"Bash(go *)", "Bash(gofmt *)", "Bash(git status*)",
				"Bash(ls *)", "Bash(cat *)", "Bash(grep *)", "Bash(rg *)",
				"Bash(find *)", "Bash(head *)", "Bash(tail *)", "Bash(wc *)", "Bash(sed -n *)",
			}
		} else {
			allowed = []string{
				"Bash(git status*)",
				"Bash(ls *)", "Bash(cat *)", "Bash(grep *)",
				"Bash(head *)", "Bash(tail *)", "Bash(wc *)",
			}
			denied = append(denied, "Bash(go *)", "Bash(find *)", "Bash(rg *)", "Bash(sed -n *)", "Bash(gofmt *)")
		}
		args = append(args, "--permission-mode", "acceptEdits", "--allowedTools")
		args = append(args, allowed...)
		args = append(args, "--disallowedTools")
		args = append(args, denied...)
		args = append(args, secretDenyRules()...)
	}

	return args, env
}

// ClaudeFields читает расход независимо от результата и типа содержимого.
func ClaudeFields(raw []byte) UsageFields {
	var envelope struct {
		Usage struct {
			Input    *int `json:"input_tokens"`
			Read     *int `json:"cache_read_input_tokens"`
			Creation *int `json:"cache_creation_input_tokens"`
			Output   *int `json:"output_tokens"`
		}
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return UsageFields{}
	}
	u := envelope.Usage
	if u.Input != nil {
		if u.Read != nil {
			*u.Input += *u.Read
		}
		if u.Creation != nil {
			*u.Input += *u.Creation
		}
	}
	return UsageFields{InputTokens: u.Input, CacheReadInputTokens: u.Read, CacheCreationInputTokens: u.Creation, OutputTokens: u.Output}
}
