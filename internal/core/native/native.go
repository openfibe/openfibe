// Package native — агентный цикл поверх Anthropic Messages API (POST
// <base_url>/v1/messages) с инструментами internal/core/native/tools.
// Клиент — только net/http и encoding/json, без SDK. Сбой модели (сеть, 5xx/429
// после повторов, 4xx, обрезка по max_tokens, лимит ходов) — это итог с IsError,
// а не ошибка Run: ошибкой остаются отмена вызывающим и неверный запрос.
package native

import (
	"bytes"
	"cmp"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/secrets"
	"github.com/openfibe/openfibe/internal/core/skills"
)

const (
	defaultMaxTurns  = 200
	defaultMaxTokens = 16384
	anthropicVersion = "2023-06-01"
	maxResponseBytes = 64 << 20 // тело ответа читается не более 64 МиБ
	bodyPreviewBytes = 500      // тело ошибки, попадающее в причину сбоя
	// maxSkillDescRunes — предел описания скилла в разделе «Скиллы» системного промпта.
	maxSkillDescRunes = 1536
)

// systemPrompt — системный промпт исполнителя (дизайн §3).
const systemPrompt = `You are the OpenFibe agent executor.
The working copy is the root of all paths: resolve relative paths from it.
Use the tools: read and edit files, search, run commands in the terminal.
Do not run git commit and do not switch branches: the changes stay in the working copy.
Finish by calling attempt_completion with a short summary.`

// defaultRetryDelays — паузы повторов при сбоях сети, 5xx и 429 (дизайн §7).
var defaultRetryDelays = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}

// Options — настройки исполнителя; нулевые значения заменяются умолчаниями.
type Options struct {
	HTTPClient      *http.Client    // nil — &http.Client{} (срок задаёт контекст)
	MaxTurns        int             // 0 — 200 ответов модели
	MaxTokens       int             // 0 — 16384
	RetryDelays     []time.Duration // nil — {2s, 4s, 8s}; число повторов = len
	TerminalTimeout time.Duration   // передаётся в tools.Options
	// Keys — хранилище ключей профиля kind api; nil — ключей нет (advisory-reviewers §4).
	Keys secrets.KeyGetter
	// Version — версия программы для имени клиента; "" — openfibe/dev (opencode-go, design §3).
	Version string
}

// Executor — нативный агентный цикл; состояние только для чтения после New.
type Executor struct {
	httpClient      *http.Client
	maxTurns        int
	maxTokens       int
	retryDelays     []time.Duration
	terminalTimeout time.Duration
	keys            secrets.KeyGetter
	stream          *StreamClient
}

// New создаёт NativeExecutor с умолчаниями для нулевых полей Options.
func New(opts Options) *Executor {
	e := &Executor{
		httpClient:      opts.HTTPClient,
		maxTurns:        opts.MaxTurns,
		maxTokens:       opts.MaxTokens,
		retryDelays:     opts.RetryDelays,
		terminalTimeout: opts.TerminalTimeout,
		keys:            opts.Keys,
	}
	if e.httpClient == nil {
		e.httpClient = &http.Client{}
	}
	if e.maxTurns <= 0 {
		e.maxTurns = defaultMaxTurns
	}
	if e.maxTokens <= 0 {
		e.maxTokens = defaultMaxTokens
	}
	if e.retryDelays == nil {
		e.retryDelays = defaultRetryDelays
	}
	// Профиль api идёт тем же клиентом и с теми же повторами, что и стенд.
	e.stream = NewStreamClient(StreamOptions{HTTPClient: e.httpClient, RetryDelays: e.retryDelays, Version: opts.Version})
	return e
}

// --- сообщение Models API -------------------------------------------------------

// chatMessage — сообщение диалога; content — строка или массив блоков (json.RawMessage).
type chatMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// messagesRequest — тело запроса Messages API (дизайн §3).
type messagesRequest struct {
	Model     string        `json:"model"`
	MaxTokens int           `json:"max_tokens"`
	System    string        `json:"system"`
	Messages  []chatMessage `json:"messages"`
	Tools     []tools.Spec  `json:"tools"`
}

// modelResponse — ответ модели; content хранится как есть (включая thinking).
type modelResponse struct {
	Content    json.RawMessage `json:"content"`
	StopReason string          `json:"stop_reason"`
	Usage      usageStats      `json:"usage"`
}

type usageStats struct {
	InputTokens              int `json:"input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
}

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolUseBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

type toolResultBlock struct {
	Type      string `json:"type"`
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error"`
}

// transcript — JSON-транскрипт диалога в RawOutput результата (дизайн §8).
type transcript struct {
	Model         string        `json:"model"`
	System        string        `json:"system"`
	Messages      []chatMessage `json:"messages"`
	ResultText    string        `json:"result_text,omitempty"`
	IsError       bool          `json:"is_error"`
	Condensations int           `json:"condensations"`
}

// stringContent кодирует строку как content сообщения.
func stringContent(s string) json.RawMessage {
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

const (
	schemaSystemNote                = "\nA structured answer schema is set: use structured_output instead of attempt_completion."
	structuredOutputDescription     = "Return the structured answer: an object that follows the schema of the task."
	attemptCompletionWithSchemaNote = "a schema is set: use structured_output instead of attempt_completion"
	structuredOutputReminder        = "Answer by calling the structured_output tool."
)

// longCheckNote — проверка проекта не уложится в срок команды terminal: её незачем
// запускать и держать ею очередь (prefer-swarm-for-code).
const longCheckNote = "Long check: the full check of the project took %s before your work, and a terminal command is stopped after %s. " +
	"Do not run the whole check or the whole test suite, it would be cut off: the gate runs it after you finish. Run only the tests of your change."

// Run ведёт диалог с моделью профиля и исполняет инструменты до итога.
// Сбой модели возвращается итогом с IsError и нулевой ошибкой.
func (e *Executor) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	start := time.Now()

	// Проверка запроса до сети (дизайн §2): любая ошибка — ошибка Run.
	// Профиль api ведётся только на чтение (advisory-reviewers §4).
	if req.Profile.Kind != config.KindLocalStand && req.Profile.Kind != config.KindAPI {
		return executor.ExecResult{}, fmt.Errorf("native executor does not support kind %s", req.Profile.Kind)
	}
	if req.Profile.Kind == config.KindAPI && req.Mode != executor.ModeReadOnly {
		return executor.ExecResult{}, errors.New("native executor: profile api requires read-only mode")
	}
	if strings.TrimSpace(req.Profile.BaseURL) == "" {
		return executor.ExecResult{}, errors.New("native executor: profile has no base_url")
	}
	if req.Profile.Model == "" {
		return executor.ExecResult{}, errors.New("native executor: profile has no model")
	}

	hasSchema := false
	schemaRaw := json.RawMessage(strings.TrimSpace(req.JSONSchema))
	var required []string
	if req.JSONSchema != "" {
		var schemaObj map[string]json.RawMessage
		if err := json.Unmarshal(schemaRaw, &schemaObj); err != nil {
			return executor.ExecResult{}, fmt.Errorf("native executor: JSONSchema is not a JSON object: %w", err)
		}
		hasSchema = true
		if r, ok := schemaObj["required"]; ok {
			_ = json.Unmarshal(r, &required)
		}
	}

	// Среда запроса уходит в инструменты: terminal исполняется в ней (design add-sandbox §7).
	var waitTurn func(ctx context.Context) (func(), error)
	opts := tools.Options{Root: req.WorkDir, Mode: req.Mode, TerminalTimeout: e.terminalTimeout, Sandbox: req.Sandbox, Toolchain: req.Toolchain}
	if req.Queue != nil {
		opts.Queue = func(ctx context.Context) (func(), error) { return waitTurn(ctx) }
	}
	set, err := tools.New(opts)
	if err != nil {
		return executor.ExecResult{}, fmt.Errorf("native executor: tool set: %w", err)
	}

	// Срок запуска: Timeout запроса, иначе TimeoutMin профиля (дизайн §9).
	timeout := req.Timeout
	if timeout <= 0 && req.Profile.TimeoutMin > 0 {
		timeout = time.Duration(req.Profile.TimeoutMin) * time.Minute
	}
	// Ожидание очереди команд проекта в срок не входит (serial-commands, design §3).
	runCtx := ctx
	var limit *workLimit
	if timeout > 0 {
		limit = newWorkLimit(ctx, timeout)
		defer limit.stop()
		runCtx = limit
	}

	system := systemPrompt
	if hasSchema {
		system += schemaSystemNote
	}
	hasSkills := len(req.Skills) > 0
	if hasSkills {
		system += skillCatalogSection(req.Skills)
	}
	if req.SystemAppend != "" {
		system += "\n\n" + req.SystemAppend
	}
	if limit := set.TerminalTimeout(); req.CheckDuration >= limit {
		system += "\n\n" + fmt.Sprintf(longCheckNote, req.CheckDuration.Round(time.Second), limit)
	}

	toolSpecs := make([]tools.Spec, 0, len(set.Specs())+2)
	for _, spec := range set.Specs() {
		if hasSchema && spec.Name == "attempt_completion" {
			continue
		}
		toolSpecs = append(toolSpecs, spec)
	}
	if hasSchema {
		toolSpecs = append(toolSpecs, tools.Spec{
			Name:        "structured_output",
			Description: structuredOutputDescription,
			InputSchema: schemaRaw,
		})
	}
	if hasSkills {
		// invoke_skill добавляется в конец списка и есть в любом режиме и при схеме.
		toolSpecs = append(toolSpecs, invokeSkillSpec())
	}

	endpoint := strings.TrimRight(req.Profile.BaseURL, "/") + "/v1/messages"
	firstMessage := chatMessage{Role: "user", Content: stringContent(req.Prompt)}
	messages := []chatMessage{firstMessage}
	// full — копия истории без сжатия (add-full-transcript §1): в неё дописываются
	// те же сообщения, что и в messages, но сжатие её не трогает. Срезы независимы:
	// condenseHistory копирует messages и подменяет Content в копии, общую память
	// между срезами делить нельзя.
	full := []chatMessage{firstMessage}
	// appendMessage — единственная точка дозаписи истории, чтобы срезы не разошлись.
	appendMessage := func(msg chatMessage) {
		messages = append(messages, msg)
		full = append(full, msg)
	}

	var (
		structured    json.RawMessage
		turns         int
		inputTokens   int
		outputTokens  int
		reminded      bool
		firstText     string // ответ текстом до напоминания о схеме
		condensations int    // число срабатываний порога сжатия (дизайн §2)
		// skillsInvoked — загруженные скиллы в порядке первого вызова;
		// попадают в итог при любом исходе, включая сбой и срок.
		skillsInvoked []string
	)

	// Порог сжатия истории: вход последнего ответа строго больше порога
	// (дизайн §2, add-native-condensation).
	condenseLimit := condenseThreshold(req.Profile.ContextWindow)
	maybeCondense := func(u usageStats) {
		if respInputTokens(u) > condenseLimit {
			condensations++
			messages = condenseHistory(messages)
		}
	}

	// progress сообщает о шаге, дополняя его накопленным (add-gui, design §5.1).
	contextUsed := 0
	progress := func(p executor.AgentProgress) {
		if req.OnProgress == nil {
			return
		}
		if p.ContextUsed > 0 {
			contextUsed = p.ContextUsed
		}
		p.ContextUsed, p.Window = contextUsed, cmp.Or(max(req.Profile.ContextWindow, 0), defaultContextWindow)
		p.InputTokens, p.OutputTokens, p.Condensations = inputTokens, outputTokens, condensations
		req.OnProgress(p)
	}

	// waitTurn ждёт очереди команд проекта для инструмента current: срок агента
	// на это время стоит, а о начале и конце ожидания сообщает ход.
	var current executor.AgentProgress
	waitTurn = func(ctx context.Context) (func(), error) {
		waited := false
		release, err := req.Queue.Acquire(ctx, func() {
			waited = true
			limit.pause()
			p := current
			p.Waiting = true
			progress(p)
		})
		if waited {
			limit.resume()
			if err == nil {
				progress(current)
			}
		}
		return release, err
	}

	// apiKey — ключ профиля api; пуст у стенда и бесплатного профиля без ключа.
	var apiKey string
	// redact вырезает ключ из текста итога: сервис может повторить его в теле отказа
	// (advisory-reviewers §4). Ключ — печатный ASCII без экранирования, замена по подстроке точна.
	redact := func(s string) string { return redactKey(s, apiKey) }

	// buildResult собирает итог с транскриптом (дизайн §8).
	buildResult := func(text string, isError, timedOut bool) executor.ExecResult {
		exitCode := 0
		switch {
		case isError:
			exitCode = 1
		case timedOut:
			exitCode = -1
		}
		text = redact(text)
		if structured != nil {
			structured = json.RawMessage(redact(string(structured)))
		}
		raw, err := json.Marshal(transcript{Model: req.Profile.Model, System: system, Messages: messages, ResultText: text, IsError: isError, Condensations: condensations})
		if err != nil {
			raw = nil
		} else {
			raw = []byte(redact(string(raw)))
		}
		// Полный транскрипт собирается только при сжатии: без сжатия RawOutput уже
		// полный, дублировать его не нужно (add-full-transcript §1).
		var fullOut []byte
		if condensations > 0 {
			fullRaw, ferr := json.Marshal(transcript{Model: req.Profile.Model, System: system, Messages: full, ResultText: text, IsError: isError, Condensations: condensations})
			if ferr == nil {
				fullOut = []byte(redact(string(fullRaw)))
			}
		}
		return executor.ExecResult{
			ExitCode:         exitCode,
			TimedOut:         timedOut,
			Duration:         time.Since(start),
			RawOutput:        raw,
			FullOutput:       fullOut,
			StructuredOutput: structured,
			ResultText:       text,
			Turns:            turns,
			InputTokens:      inputTokens,
			OutputTokens:     outputTokens,
			IsError:          isError,
			SkillsInvoked:    skillsInvoked,
		}
	}

	// Номер сессии профиля api: случайное число, постоянное в пределах запуска
	// (opencode-go, design §2). Уходит заголовком только адресу OpenCode.
	var session string
	// Ключ профиля api берётся из хранилища до сети: платному без ключа — сбой
	// с причиной, бесплатный идёт без ключа (advisory-reviewers §4).
	if req.Profile.Kind == config.KindAPI {
		key, reason := secrets.ProfileKey(ctx, e.keys, req.Profile)
		if reason != "" {
			return buildResult(reason, true, false), nil
		}
		apiKey = key
		raw := make([]byte, 16)
		if _, err := crand.Read(raw); err != nil {
			return executor.ExecResult{}, fmt.Errorf("native executor: session id: %w", err)
		}
		session = hex.EncodeToString(raw)
	}

	// checkContext различает отмену вызывающим (ошибка Run) и истёкший срок (TimedOut).
	checkContext := func() (executor.ExecResult, error, bool) {
		if ctx.Err() != nil {
			return buildResult("interrupted by the caller", true, false), fmt.Errorf("native agent interrupted: %w", ctx.Err()), true
		}
		if runCtx.Err() != nil {
			return buildResult("", false, true), nil, true
		}
		return executor.ExecResult{}, nil, false
	}

	for {
		if turns >= e.maxTurns {
			return buildResult(fmt.Sprintf("turn limit exhausted (%d)", e.maxTurns), true, false), nil
		}

		// Запрос к модели выбирается видом профиля: стенд — прежний Messages API,
		// api — StreamClient в формате профиля (advisory-reviewers §4).
		var (
			resp     modelResponse
			failText string
			ok       bool
		)
		if req.Profile.Kind == config.KindAPI {
			msgs := make([]Message, len(messages))
			for i, m := range messages {
				msgs[i] = Message(m)
			}
			resp, failText, ok = e.apiRequest(runCtx, StreamRequest{
				BaseURL:   req.Profile.BaseURL,
				Model:     req.Profile.Model,
				System:    system,
				MaxTokens: e.maxTokens,
				Messages:  msgs,
				Tools:     toolSpecs,
				Format:    req.Profile.FormatOf(),
				APIKey:    apiKey,
				Session:   session,
			})
		} else {
			resp, failText, ok = e.request(runCtx, endpoint, messagesRequest{
				Model:     req.Profile.Model,
				MaxTokens: e.maxTokens,
				System:    system,
				Messages:  messages,
				Tools:     toolSpecs,
			})
		}
		if !ok {
			if res, err, stopped := checkContext(); stopped {
				return res, err
			}
			return buildResult(failText, true, false), nil
		}

		var blocks []json.RawMessage
		if err := json.Unmarshal(resp.Content, &blocks); err != nil {
			return buildResult(fmt.Sprintf("model returned unparsable content: %v", err), true, false), nil
		}
		turns++
		inputTokens += resp.Usage.InputTokens + resp.Usage.CacheReadInputTokens + resp.Usage.CacheCreationInputTokens
		outputTokens += resp.Usage.OutputTokens
		progress(executor.AgentProgress{ContextUsed: respInputTokens(resp.Usage) + resp.Usage.OutputTokens})
		// ответ ассистента возвращается модели как есть, включая thinking (дизайн §4);
		appendMessage(chatMessage{Role: "assistant", Content: resp.Content})

		var toolUses []toolUseBlock
		var textParts []string
		for _, raw := range blocks {
			var probe struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(raw, &probe) != nil {
				continue
			}
			switch probe.Type {
			case "tool_use":
				var tu toolUseBlock
				if json.Unmarshal(raw, &tu) == nil {
					toolUses = append(toolUses, tu)
				}
			case "text":
				var tb textBlock
				if json.Unmarshal(raw, &tb) == nil {
					textParts = append(textParts, tb.Text)
				}
			}
		}

		// Блоки tool_use исполняются по порядку при любом stop_reason (дизайн §5).
		if len(toolUses) > 0 {
			results := make([]toolResultBlock, 0, len(toolUses))
			for _, tu := range toolUses {
				current = executor.AgentProgress{Tool: tu.Name, Target: ToolTarget(tu.Input)}
				progress(current)
				switch {
				case hasSchema && tu.Name == "structured_output":
					input, problem := checkStructuredInput(tu.Input, required)
					if problem != "" {
						results = append(results, toolResultBlock{Type: "tool_result", ToolUseID: tu.ID, Content: problem, IsError: true})
						continue
					}
					structured = input
					return buildResult("", false, false), nil
				case hasSchema && tu.Name == "attempt_completion":
					results = append(results, toolResultBlock{Type: "tool_result", ToolUseID: tu.ID, Content: attemptCompletionWithSchemaNote, IsError: true})
					continue
				case hasSkills && tu.Name == "invoke_skill":
					// invoke_skill перехватывается до set.Exec: его результат
					// формирует исполнитель, предел вывода набора к нему не применяется.
					content, isErr, invoked := invokeSkillResult(req.Skills, tu.Input)
					if invoked != "" && !containsName(skillsInvoked, invoked) {
						skillsInvoked = append(skillsInvoked, invoked)
					}
					results = append(results, toolResultBlock{Type: "tool_result", ToolUseID: tu.ID, Content: content, IsError: isErr})
					continue
				}
				tr := set.Exec(runCtx, tu.Name, tu.Input)
				results = append(results, toolResultBlock{Type: "tool_result", ToolUseID: tu.ID, Content: tr.Content, IsError: tr.IsError})
				// Заражение рабочей копии завершает запуск (design add-sandbox §13):
				// следующий запрос к модели не делается, git в этой копии не запускается.
				if tErr := set.Tainted(); tErr != nil {
					return buildResult(fmt.Sprintf("working copy is tainted: %v", tErr), true, false), fmt.Errorf("native executor: %w", tErr)
				}
				if tr.Done {
					// Готовый итог возвращается как есть, даже если срок истёк в тот же момент (дизайн §9).
					return buildResult(tr.Content, false, false), nil
				}
			}
			rawResults, err := json.Marshal(results)
			if err != nil {
				return buildResult(fmt.Sprintf("build tool results: %v", err), true, false), nil
			}
			appendMessage(chatMessage{Role: "user", Content: rawResults})
			maybeCondense(resp.Usage)
			if res, err, stopped := checkContext(); stopped {
				return res, err
			}
			continue
		}

		// Ответ без блоков tool_use (дизайн §5).
		if resp.StopReason == "max_tokens" {
			return buildResult("model response was cut off by max_tokens", true, false), nil
		}
		if hasSchema && !reminded {
			reminded = true
			firstText = strings.TrimSpace(strings.Join(textParts, "\n"))
			appendMessage(chatMessage{Role: "user", Content: stringContent(structuredOutputReminder)})
			maybeCondense(resp.Usage)
			if res, err, stopped := checkContext(); stopped {
				return res, err
			}
			continue
		}
		if hasSchema {
			res := buildResult("model did not return structured_output", true, false)
			res.UnstructuredText = redact(cmp.Or(strings.TrimSpace(strings.Join(textParts, "\n")), firstText))
			return res, nil
		}
		return buildResult(strings.Join(textParts, "\n"), false, false), nil
	}
}

// ToolTarget — на что направлен вызов: путь, шаблон, команда или имя из входа.
func ToolTarget(input json.RawMessage) string {
	var in struct{ Path, Command, Pattern, Name string }
	if json.Unmarshal(input, &in) != nil {
		return ""
	}
	if in.Pattern != "" && in.Path != "" {
		return in.Pattern + " " + in.Path
	}
	return cmp.Or(in.Path, in.Command, in.Pattern, in.Name)
}

// SkillCatalogSection, InvokeSkillSpec и InvokeSkill — скиллы агента для диалога
// (add-gui, design §4.4): тот же каталог, инструмент и обрезка тела.
func SkillCatalogSection(catalog []executor.SkillRef) string { return skillCatalogSection(catalog) }

func InvokeSkillSpec() tools.Spec { return invokeSkillSpec() }

func InvokeSkill(catalog []executor.SkillRef, input json.RawMessage) (content string, isErr bool) {
	content, isErr, _ = invokeSkillResult(catalog, input)
	return content, isErr
}

// skillCatalogSection — раздел «Скиллы» системного промпта (дизайн §4):
// заголовок с приглашением загрузить скилл и по строке «- имя: описание»
// (описание до 1536 рунов, переводы строк заменены пробелами; без описания — «- имя»).
func skillCatalogSection(skills []executor.SkillRef) string {
	var b strings.Builder
	b.WriteString("\n\n## Skills\nProject skills are instructions for typical tasks. " +
		"If the task matches a skill, load it by calling invoke_skill.")
	for _, s := range skills {
		desc := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(s.Description)
		if r := []rune(desc); len(r) > maxSkillDescRunes {
			desc = string(r[:maxSkillDescRunes])
		}
		b.WriteString("\n- " + s.Name)
		if desc != "" {
			b.WriteString(": " + desc)
		}
	}
	return b.String()
}

// invokeSkillSpec — спецификация инструмента invoke_skill (дизайн §5).
func invokeSkillSpec() tools.Spec {
	return tools.Spec{
		Name:        "invoke_skill",
		Description: "Load the instructions of a skill by its name from the Skills section of the system prompt.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string","description":"skill name"}},"required":["name"]}`),
	}
}

// invokeSkillResult обрабатывает вызов invoke_skill (дизайн §5): разбор входа
// {name}, поиск имени в каталоге, обрезка тела. Возвращает текст результата,
// признак ошибки инструмента и имя скилла при успехе (пустое — иначе).
func invokeSkillResult(catalog []executor.SkillRef, input json.RawMessage) (content string, isErr bool, name string) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return fmt.Sprintf("invalid invoke_skill input: %v", err), true, ""
	}
	var names []string
	for _, s := range catalog {
		names = append(names, s.Name)
		if s.Name == in.Name {
			return truncateSkillBody(s.Body), false, s.Name
		}
	}
	return fmt.Sprintf("unknown skill %s; available: %s", in.Name, strings.Join(names, ", ")), true, ""
}

// truncateSkillBody обрезает тело скилла до skills.MaxInjectBytes байт с откатом
// к началу руны; строка обрезки в лимит не входит.
func truncateSkillBody(body string) string {
	if len(body) <= skills.MaxInjectBytes {
		return body
	}
	limit := skills.MaxInjectBytes
	for limit > 0 && !utf8.RuneStart(body[limit]) {
		limit--
	}
	return body[:limit] + fmt.Sprintf("\n[skill truncated: %d bytes of %d]", limit, len(body))
}

// containsName проверяет наличие имени в списке.
func containsName(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkStructuredInput проверяет вход structured_output: только required
// верхнего уровня (дизайн §6). Возвращает вход при успехе и текст ошибки
// инструмента иначе.
func checkStructuredInput(input json.RawMessage, required []string) (json.RawMessage, string) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil {
		return nil, fmt.Sprintf("structured_output: invalid input: %v", err)
	}
	var missing []string
	for _, name := range required {
		if _, ok := fields[name]; !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, "missing required fields: " + strings.Join(missing, ", ")
	}
	return input, ""
}

// request отправляет запрос к модели с повторами (дизайн §7). Повтор — только
// при живом контексте и в остатке пауз RetryDelays; иначе возвращается текст
// причины сбоя.
func (e *Executor) request(ctx context.Context, endpoint string, payload messagesRequest) (modelResponse, string, bool) {
	body, err := json.Marshal(payload)
	if err != nil {
		return modelResponse{}, fmt.Sprintf("build model request: %v", err), false
	}
	failText := ""
	for attempt := 0; ; attempt++ {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return modelResponse{}, fmt.Sprintf("model request: %v", err), false
		}
		httpReq.Header.Set("content-type", "application/json")
		httpReq.Header.Set("anthropic-version", anthropicVersion)
		httpReq.Header.Set("x-api-key", "local")

		retryable := false
		resp, err := e.httpClient.Do(httpReq)
		if err == nil {
			data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
			resp.Body.Close()
			switch {
			case readErr != nil:
				err = readErr
			case resp.StatusCode == http.StatusOK:
				var parsed modelResponse
				if jsonErr := json.Unmarshal(data, &parsed); jsonErr != nil {
					return modelResponse{}, fmt.Sprintf("model returned unparsable JSON: %v", jsonErr), false
				}
				return parsed, "", true
			case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
				failText = fmt.Sprintf("model returned %d: %s", resp.StatusCode, bodyPreview(data))
				retryable = true
			default:
				failText = fmt.Sprintf("model returned %d: %s", resp.StatusCode, bodyPreview(data))
			}
		}
		if err != nil {
			// Ошибку транспорта повторяем только при живом контексте (дизайн §7, §9).
			failText = fmt.Sprintf("model request: %v", err)
			retryable = ctx.Err() == nil
		}
		if !retryable || ctx.Err() != nil || attempt >= len(e.retryDelays) {
			return modelResponse{}, failText, false
		}
		// Пауза повтора прерывается контекстом.
		timer := time.NewTimer(e.retryDelays[attempt])
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return modelResponse{}, failText, false
		}
	}
}

// apiRequest отправляет запрос профиля api через StreamClient: повторами и клиентом
// служат те же RetryDelays и HTTPClient исполнителя. StreamReply переводится в modelResponse.
func (e *Executor) apiRequest(ctx context.Context, req StreamRequest) (modelResponse, string, bool) {
	reply, err := e.stream.Send(ctx, req, nil)
	if err != nil {
		return modelResponse{}, err.Error(), false
	}
	return modelResponse{
		Content:    reply.Content,
		StopReason: reply.StopReason,
		Usage: usageStats{
			InputTokens:              reply.Usage.InputTokens,
			CacheReadInputTokens:     reply.Usage.CacheReadInputTokens,
			CacheCreationInputTokens: reply.Usage.CacheCreationInputTokens,
			OutputTokens:             reply.Usage.OutputTokens,
		},
	}, "", true
}

// bodyPreview — первые bodyPreviewBytes байт тела ответа для причины сбоя.
func bodyPreview(data []byte) string {
	if len(data) > bodyPreviewBytes {
		return string(data[:bodyPreviewBytes])
	}
	return string(data)
}
