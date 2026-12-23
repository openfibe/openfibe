package chat

// Ход с Claude (add-gui 6.3, design §6): claude ведёт свой цикл, а инструменты
// fibe получает от MCP-сервера хода. Вызовы идут через тот же exec, что у
// локальной модели: режимы, подтверждения, запрет секретов и снимки общие.
// Ответы модели и результаты инструментов пишутся в историю по мере хода.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/proc"
)

// claudeCallTimeout — срок одного вызова инструмента: вопрос ждёт человека внутри
// вызова (§6). Без него claude обрывает вызов через 300 с тишины (6.1).
const claudeCallTimeout = 7 * 24 * time.Hour

// claudePrefix — так claude называет инструменты сервера fibe; в историю идёт имя без него.
const claudePrefix = "mcp__" + mcpserve.Name + "__"

// claudeRecordWait — сколько вызов ждёт, пока его tool_use дойдёт потоком до истории.
const claudeRecordWait = 3 * time.Second

// errNoClaudeSession — продолжить сессию claude не удалось: она не началась.
var errNoClaudeSession = errors.New("the claude session did not start")

// claudeRun — состояние одного запуска внешней программы: claude или codex.
type claudeRun struct {
	program string // имя программы в причинах сбоя
	link    history.ClaudeLink
	stop    context.CancelCauseFunc // снимает процесс
	// writeGate — FIFO-очередь изменяющих вызовов: только один за раз, в
	// порядке поступления, и ожидание разрешения терминала входит в его
	// владение. При ожидании решения освобождается только доступ к файлам.
	access    sync.RWMutex
	writeGate writeGate
	stderr    []byte

	// linkMu сериализует обновление cl.link и запись связи в историю:
	// параллельные вызовы не должны записать более ранний Synced поверх
	// уже записанного большего.
	linkMu       sync.Mutex
	mu           sync.Mutex
	err          error // ход нельзя продолжать
	cond         *sync.Cond
	started      bool                 // claude сообщил о начале сессии
	pending      *claudeMessage       // собираемый ответ модели
	recorded     map[string]int64     // tool_use в истории → его сообщение
	registeredAt map[string]time.Time // момент публикации ID для ожидающего Codex
	answered     map[string]bool      // вызовы, чей результат уже пишут (claim)
	usage        native.StreamUsage
	usageID      string
	sent         bool
	usageVersion int
	att          executor.Attempt // намерение попытки оркестратора для приёмника расхода
	flushed      claudeFlushed    // последний записанный ответ API
	model        string           // имя модели у claude, для окна из итога
	steps        int
	counted      bool // шаги считает движок, а не запись ответов
	limit        bool
	result       *claudeResult
}

// claudeFlushed — записанная часть ответа API: вызов MCP, пришедший раньше конца
// ответа, записывает его по частям, а вход и шаг у ответа один.
type claudeFlushed struct {
	id  string
	out int
}

type claudeMessage struct {
	id     string
	blocks []json.RawMessage
	usage  native.StreamUsage
}

type claudeResult struct {
	isError bool
	subtype string
	text    string
	windows map[string]int
}

// writeGate — FIFO-очередь на один изменяющий вызов. Билет ставится в конец
// при входе; освобождение передаёт владение строго первому ожидающему.
// Отмена контекста снимает только свой билет: ход и остальные не трогаются.
type writeGate struct {
	mu    sync.Mutex
	queue []*writeTicket
	inUse bool
}

type writeTicket struct {
	granted     chan struct{}
	grantedFlag bool
}

func (g *writeGate) acquire(ctx context.Context) (func(), bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	t := &writeTicket{granted: make(chan struct{})}
	g.mu.Lock()
	if !g.inUse && len(g.queue) == 0 {
		g.inUse = true
		g.mu.Unlock()
		if ctx.Err() != nil {
			// Отмена пришла вместе с получением ворот: владение не брать.
			g.release()
			return nil, false
		}
		return g.release, true
	}
	g.queue = append(g.queue, t)
	g.mu.Unlock()
	select {
	case <-t.granted:
		return g.release, true
	case <-ctx.Done():
		g.mu.Lock()
		if t.grantedFlag {
			// Владение уже передано этому билету: вызывающий увидит
			// отменённый контекст и отпустит ворота без исполнения.
			g.mu.Unlock()
			return g.release, true
		}
		for i, q := range g.queue {
			if q == t {
				g.queue = append(g.queue[:i], g.queue[i+1:]...)
				break
			}
		}
		g.mu.Unlock()
		return nil, false
	}
}

func (g *writeGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.queue) == 0 {
		g.inUse = false
		return
	}
	next := g.queue[0]
	g.queue = g.queue[1:]
	next.grantedFlag = true
	close(next.granted)
	// inUse остаётся: владение передаётся первому в очереди.
}

// acquireWrite занимает очередь изменяющих вызовов; отмена HTTP-запроса
// снимает ожидание, не трогая ход. Освобождение — возвращённая функция.
func (cl *claudeRun) acquireWrite(ctx context.Context) (func(), bool) {
	return cl.writeGate.acquire(ctx)
}

// markClaudeStarted отмечает начало сессии и записывает связь в историю.
// Обновление памяти и запись идут под linkMu: параллельный claudeSynced не
// запишет прежнюю связь поверх новой.
func (r *turnRun) markClaudeStarted(cl *claudeRun, sessionID string) error {
	cl.linkMu.Lock()
	defer cl.linkMu.Unlock()
	cl.mu.Lock()
	cl.started = true
	if sessionID != "" {
		cl.link.ClaudeID = sessionID
	}
	link := cl.link
	cl.mu.Unlock()
	return r.s.opts.Store.SetClaudeLink(context.Background(), link)
}

// fail снимает процесс: ход нельзя продолжать.
func (cl *claudeRun) fail(err error) {
	cl.mu.Lock()
	if cl.err == nil {
		cl.err = err
	}
	cl.mu.Unlock()
	cl.stop(err)
}

// claudeBinary — программа claude профиля p.
func (s *Service) claudeBinary(p config.Profile) string {
	if p.Kind == config.KindCLITemplate && p.Program != "" {
		return p.Program
	}
	if s.opts.Claude != "" {
		return s.opts.Claude
	}
	return "claude"
}

// claudeMissing — почему claude профиля p не запустить; "" — запускается.
func (s *Service) claudeMissing(p config.Profile) string {
	if _, err := exec.LookPath(s.claudeBinary(p)); err != nil {
		return ClaudeMissing
	}
	return ""
}

// claudeWindow — окно модели claude или codex: из профиля, иначе сообщённое программой прежде.
func (s *Service) claudeWindow(p config.Profile) int {
	if p.ContextWindow > 0 {
		return p.ContextWindow
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windows[windowKey(p)]
}

// windowKey — ключ окна, которое сообщила внешняя программа.
func windowKey(p config.Profile) string {
	if isCodex(p) {
		return "codex " + p.Model
	}
	return "claude " + p.Model
}

func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// claudeLoop ведёт ход запусками once внешней программы; пустое состояние — ход
// ждёт ответа человека.
func (r *turnRun) claudeLoop(once func(fresh bool) (history.TurnState, string, error)) (history.TurnState, string) {
	state, reason, err := once(false)
	if errors.Is(err, errNoClaudeSession) && r.ctx.Err() == nil {
		// Сессию продолжить не вышло (её удалили или программа обновилась): новая.
		state, reason, err = once(true)
	}
	if err != nil {
		return history.TurnFailed, err.Error()
	}
	return state, reason
}

// claudeOnce — один запуск claude; fresh — не продолжать прежнюю сессию.
func (r *turnRun) claudeOnce(fresh bool) (history.TurnState, string, error) {
	ctx := context.Background()
	store := r.s.opts.Store
	all, err := store.Messages(ctx, r.d.id)
	if err != nil {
		return "", "", err
	}
	msgs := live(all)
	system := r.model.prompt
	prompt, images, link, resume, err := r.claudePlan(all, msgs, r.model.snapshot.Fingerprint, fresh)
	if err != nil {
		return "", "", err
	}
	stdin, streamInput, err := r.claudeInput(prompt, images)
	if err != nil {
		return "", "", err
	}

	dir, err := os.MkdirTemp("", "fibe-claude-")
	if err != nil {
		return "", "", fmt.Errorf("prepare claude run: %w", err)
	}
	defer os.RemoveAll(dir)
	srv, err := mcpserve.Start(r.claudeTools(), r.mcpCall)
	if err != nil {
		return "", "", err
	}
	defer srv.Close()
	mcpFile, err := srv.WriteConfig(dir, claudeCallTimeout)
	if err != nil {
		return "", "", err
	}

	model := r.model.profile.Model
	if model == "" {
		model = "sonnet"
	}
	// Из встроенных инструментов claude — только поиск, если он есть у профиля: страницы
	// он читает через web_fetch с согласием (chat-web §6).
	builtin, allowed := "", claudePrefix+"*"
	if searches(r.model.profile) {
		builtin, allowed = "WebSearch", allowed+" WebSearch"
	}
	args := []string{"-p", "--model", model, "--tools", builtin, "--mcp-config", mcpFile, "--strict-mcp-config",
		"--setting-sources", "", "--allowedTools", allowed, "--system-prompt", system,
		"--output-format", "stream-json", "--include-partial-messages", "--verbose"}
	if r.model.profile.Effort != "" {
		args = append(args, "--effort", r.model.profile.Effort)
	}
	if streamInput {
		args = append(args, "--input-format", "stream-json")
	}
	if resume {
		args = append(args, "--resume", link.ClaudeID)
	} else {
		link.ClaudeID = newSessionID()
		args = append(args, "--session-id", link.ClaudeID)
	}
	if len(msgs) > 0 {
		link.Synced = msgs[len(msgs)-1].ID // claude узнаёт всё до этого места из сессии или пересказа
	}

	// Вызовы инструментов живут не дольше процесса: снятый claude их не ждёт.
	turnCtx := r.ctx
	runCtx, stop := context.WithCancelCause(turnCtx)
	defer stop(nil)
	cl := &claudeRun{program: "claude", link: link, stop: stop, recorded: map[string]int64{}, answered: map[string]bool{}, steps: r.steps(msgs)}
	cl.att = r.planOrchestratorAttempt()
	cl.cond = sync.NewCond(&cl.mu)
	r.cl, r.ctx = cl, runCtx
	defer func() { r.cl, r.ctx = nil, turnCtx }()

	env := append(os.Environ(),
		fmt.Sprintf("MCP_TOOL_TIMEOUT=%d", claudeCallTimeout.Milliseconds()),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	lines := &lineWriter{line: r.claudeLine}
	r.act("")
	// Граница транспорта попыток: запуск процесса — фактическая отправка.
	res, runErr := proc.RunObserved(runCtx, r.model.repo, env, stdin, proc.DefaultGracePeriod, lines, func() { r.confirmOrchestrator(cl) },
		r.s.claudeBinary(r.model.profile), args...)
	lines.close()
	cl.stderr = res.Stderr
	if err := r.claudeFlush(); err != nil { // claude вышел посреди ответа
		cl.fail(err)
	}
	stop(nil)
	srv.Close() // после него вызовов нет: r.abort читается без гонок
	return r.claudeEnd(turnCtx, runCtx, resume, runErr)
}

// claudeEnd — состояние хода по итогу запуска. Всё, кроме успеха, снимает связь
// с сессией claude: она могла оборваться посреди вызова и не узнать записанного
// после него — следующий ход начнёт новую.
func (r *turnRun) claudeEnd(turnCtx, runCtx context.Context, resume bool, runErr error) (history.TurnState, string, error) {
	state, reason, err := r.claudeOutcome(turnCtx, runCtx, resume, runErr)
	r.noteOutcomeGap(state)
	if state != history.TurnDone {
		err = errors.Join(err, r.s.opts.Store.DropClaudeLink(context.Background(), r.d.id))
	}
	return state, reason, err
}

// planOrchestratorAttempt фиксирует намерение отправки оркестратора в приёмник
// расхода (complete-token-accounting); nil-приёмник даёт пустое намерение.
func (r *turnRun) planOrchestratorAttempt() executor.Attempt {
	sink := r.usageSink()
	if sink == nil {
		return executor.Attempt{}
	}
	band := executor.BandFree
	if r.model.profile.Lane == config.LanePaid {
		band = executor.BandPaid
	}
	return sink.Plan(fmt.Sprintf("turn-%d", r.turn), "orchestrator", r.model.name, band)
}

// confirmOrchestrator подтверждает отправку на границе транспорта: запуск
// процесса CLI — фактическая отправка запроса модели.
func (r *turnRun) confirmOrchestrator(cl *claudeRun) {
	if sink := r.usageSink(); sink != nil && cl != nil && cl.att.ID != "" {
		cl.sent = true
		sink.ConfirmSent(cl.att)
		sink.Observe(cl.att, executor.Observation{EventID: "cli", Inexact: true})
	}
}

// Части одного ответа заменяют известные поля. Сводный итог покрывает ответы.
func (r *turnRun) cliPart(id string, fields executor.UsageFields, summary bool) {
	cl := r.cl
	sink := r.usageSink()
	if sink == nil || cl == nil || cl.att.ID == "" {
		return
	}
	cl.usageVersion++
	if summary {
		id = ""
	} else if id == "" {
		id = cl.usageID
	}
	if id == "" && !summary {
		id = fmt.Sprintf("part-%d", cl.usageVersion)
	}
	if !summary {
		cl.usageID = id
	}
	sink.Observe(cl.att, executor.Observation{Reply: id, EventID: fmt.Sprintf("part-%d", cl.usageVersion), Summary: summary, Version: cl.usageVersion, Semantics: executor.UsageSnapshot, Usage: fields, Inexact: true})
}

// noteOutcomeGap закрывает попытку хода: успех — штатно, отмена, сбой или
// обрыв без записанного итога — пропуском по причине исхода.
func (r *turnRun) noteOutcomeGap(state history.TurnState) {
	cl := r.cl
	sink := r.usageSink()
	if cl == nil || sink == nil || cl.att.ID == "" {
		return
	}

	if !cl.sent {
		sink.Cancel(cl.att)
		return
	}
	defer sink.Finish(cl.att)
	switch state {
	case history.TurnStopped:
		sink.NoteGap(cl.att, executor.GapCancelled)
	case history.TurnFailed:
		if cl.result == nil {
			sink.NoteGap(cl.att, executor.GapStreamBroken)
		} else {
			sink.NoteGap(cl.att, executor.GapAPIError)
		}
	}
}

func (r *turnRun) claudeOutcome(turnCtx, runCtx context.Context, resume bool, runErr error) (history.TurnState, string, error) {
	cl := r.cl
	cl.mu.Lock()
	started, result, limit, failed := cl.started, cl.result, cl.limit, cl.err
	cl.mu.Unlock()
	if failed == nil {
		failed = r.abortFor(turnCtx)
	}
	switch {
	case turnCtx.Err() != nil:
		return history.TurnStopped, errors.Join(errStopped, r.keepPartial()).Error(), nil
	case errors.Is(context.Cause(runCtx), errDeclined):
		return history.TurnStopped, declinedText, nil
	case failed != nil:
		return history.TurnFailed, failed.Error(), nil
	case limit:
		return history.TurnLimit, fmt.Sprintf("step limit reached (%d model replies)", r.s.opts.MaxSteps), nil
	case !started && resume:
		return "", "", errNoClaudeSession
	}
	// Вызов вопроса или роя claude бросил (срок вышел): ход ждёт ответа, продолжит
	// новая сессия. Решение по команде продолжить нечем — ход кончается сбоем,
	// FinishTurn закрывает карточку.
	open, err := r.s.opts.Store.OpenPending(context.Background(), r.d.id)
	if err != nil {
		return "", "", err
	}
	if slices.ContainsFunc(open, func(p history.Pending) bool { return p.Kind != history.PendingCommand }) {
		return "", "", nil
	}
	if result == nil {
		msg := strings.TrimSpace(string(tail(cl.stderr, 2000)))
		if runErr != nil {
			msg = strings.TrimSpace(runErr.Error() + ": " + msg)
		}
		return history.TurnFailed, cl.program + " stopped without a result: " + msg, nil
	}
	if result.isError {
		return history.TurnFailed, cl.program + ": " + firstNonEmpty(result.text, result.subtype), nil
	}
	return history.TurnDone, "", nil
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func tail(b []byte, n int) []byte {
	if len(b) > n {
		return b[len(b)-n:]
	}
	return b
}

// claudeTools — инструменты хода для MCP, как у локальной модели.
func (r *turnRun) claudeTools() []mcpserve.Tool {
	var out []mcpserve.Tool
	for _, sp := range r.specs() {
		out = append(out, mcpserve.Tool{Name: sp.Name, Description: sp.Description, InputSchema: sp.InputSchema})
	}
	return out
}

// specs — объявленные модели инструменты хода.
func (r *turnRun) specs() []tools.Spec {
	specs := slices.DeleteFunc(r.set.Specs(), func(x tools.Spec) bool { return x.Name == "attempt_completion" })
	specs = append(specs, sessionTools...)
	if r.model.mode == ModeBuild {
		specs = append(specs, implementationTool())
	}
	if r.model.stages {
		specs = append(specs, stageSpec)
	}
	if len(r.model.skills) > 0 {
		specs = append(specs, native.InvokeSkillSpec())
	}
	if r.model.scout.name != "" {
		specs = append(specs, exploreSpec)
	}
	specs = append(specs, webFetchSpec, askUserSpec)
	if r.model.swarm == "" {
		specs = append(specs, r.model.swarmSpec())
	}
	if r.model.follow {
		specs = append(specs, followSpecs()...)
	}
	return specs
}

// claudeEvent — строка потока claude (--output-format stream-json).
type claudeEvent struct {
	Type       string          `json:"type"`
	Subtype    string          `json:"subtype"`
	Message    json.RawMessage `json:"message"`
	Event      json.RawMessage `json:"event"`
	IsError    bool            `json:"is_error"`
	Result     string          `json:"result"`
	ModelUsage map[string]struct {
		ContextWindow int `json:"contextWindow"`
	} `json:"modelUsage"`
}

type claudeAPIMessage struct {
	ID      string             `json:"id"`
	Model   string             `json:"model"`
	Content []json.RawMessage  `json:"content"`
	Usage   native.StreamUsage `json:"usage"`
}

type claudeStreamEvent struct {
	Type    string           `json:"type"`
	Index   int              `json:"index"`
	Message claudeAPIMessage `json:"message"`
	Block   struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"content_block"`
	Delta struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	} `json:"delta"`
	Usage *struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

// claudeLine разбирает строку потока; незнакомое пропускается (§ Risks: поток меняется).
func (r *turnRun) claudeLine(line []byte) {
	var ev claudeEvent
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	cl := r.cl
	switch ev.Type {
	case "system":
		if ev.Subtype == "init" {
			if err := r.markClaudeStarted(cl, ""); err != nil {
				cl.fail(err)
			}
		}
	case "stream_event":
		r.claudeStream(ev.Event)
	case "assistant":
		var m claudeAPIMessage
		if json.Unmarshal(ev.Message, &m) != nil {
			return
		}
		r.cliPart(m.ID, executor.ClaudeFields(ev.Message), false)
		r.claudeAssistant(m)
	case "user":
		r.claudeResults(ev.Message)
	case "result":
		r.cliPart("", executor.ClaudeFields(line), true)
		res := &claudeResult{isError: ev.IsError, subtype: ev.Subtype, text: ev.Result, windows: map[string]int{}}
		for name, u := range ev.ModelUsage {
			res.windows[name] = u.ContextWindow
		}
		cl.mu.Lock()
		cl.result = res
		model := cl.model
		cl.mu.Unlock()
		r.claudeLearnWindow(res.windows[model])
	}
}

func (r *turnRun) claudeStream(raw json.RawMessage) {
	var ev claudeStreamEvent
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	cl := r.cl
	switch ev.Type {
	case "message_start":
		var e struct{ Message json.RawMessage }
		if json.Unmarshal(raw, &e) == nil {
			cl.usageID = ""
			r.cliPart(ev.Message.ID, executor.ClaudeFields(e.Message), false)
		}
		cl.mu.Lock()
		cl.usage = ev.Message.Usage
		cl.mu.Unlock()
	case "content_block_start":
		if ev.Block.Type == "tool_use" {
			r.delta(native.StreamEvent{Kind: native.StreamToolStart, Index: ev.Index, ToolID: ev.Block.ID, ToolName: strings.TrimPrefix(ev.Block.Name, claudePrefix)})
		}
	case "content_block_delta":
		switch ev.Delta.Type {
		case "text_delta":
			r.delta(native.StreamEvent{Kind: native.StreamText, Index: ev.Index, Text: ev.Delta.Text})
		case "thinking_delta":
			r.delta(native.StreamEvent{Kind: native.StreamThinking, Index: ev.Index, Text: ev.Delta.Thinking})
		}
	case "message_delta":
		if ev.Usage != nil {
			r.cliPart("", executor.ClaudeFields(raw), false)
			cl.mu.Lock()
			cl.usage.OutputTokens = ev.Usage.OutputTokens
			if cl.pending != nil {
				cl.pending.usage.OutputTokens = ev.Usage.OutputTokens
			}
			cl.mu.Unlock()
		}
	case "message_stop":
		if err := r.claudeFlush(); err != nil {
			cl.fail(err)
		}
	}
}

// claudeAssistant добавляет блоки ответа; ответ API приходит одним или несколькими событиями.
func (r *turnRun) claudeAssistant(m claudeAPIMessage) {
	cl := r.cl
	cl.mu.Lock()
	other := cl.pending != nil && cl.pending.id != m.ID
	cl.mu.Unlock()
	if other {
		if err := r.claudeFlush(); err != nil {
			cl.fail(err)
		}
	}
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.pending == nil {
		cl.pending = &claudeMessage{id: m.ID, usage: cl.usage}
	}
	if m.Model != "" {
		cl.model = m.Model
	}
	u := m.Usage
	if u.InputTokens+u.CacheReadInputTokens+u.CacheCreationInputTokens > 0 {
		out := max(u.OutputTokens, cl.pending.usage.OutputTokens)
		cl.pending.usage = u
		cl.pending.usage.OutputTokens = out
	}
	for _, b := range m.Content {
		cl.pending.blocks = append(cl.pending.blocks, bareToolName(b))
	}
}

// bareToolName снимает с имени tool_use приставку сервера и служебные поля claude.
func bareToolName(b json.RawMessage) json.RawMessage {
	var x map[string]json.RawMessage
	if json.Unmarshal(b, &x) != nil {
		return b
	}
	var kind string
	_ = json.Unmarshal(x["type"], &kind)
	if kind != "tool_use" {
		return b
	}
	var name string
	_ = json.Unmarshal(x["name"], &name)
	x["name"] = mustJSON(strings.TrimPrefix(name, claudePrefix))
	delete(x, "caller")
	return mustJSON(x)
}

// claudeResults записывает результаты, которые claude получил не от fibe:
// например, сам оборвал вызов по сроку.
func (r *turnRun) claudeResults(raw json.RawMessage) {
	var m struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	blocks, _ := blocksOf(m.Content)
	for _, b := range blocks {
		var x struct {
			Type      string          `json:"type"`
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
			IsError   bool            `json:"is_error"`
		}
		if json.Unmarshal(b, &x) != nil || x.Type != "tool_result" {
			continue
		}
		cl := r.cl
		if !cl.claim(x.ToolUseID) {
			continue
		}
		text := strings.Join(textsOf(x.Content), "\n")
		if text == "" {
			_ = json.Unmarshal(x.Content, &text)
		}
		saved, err := r.append(history.Message{Role: "user", Content: resultContent(x.ToolUseID, text, x.IsError)})
		if err == nil {
			err = r.claudeSynced(saved.ID)
		}
		if err != nil {
			cl.fail(err)
		}
	}
}

func (r *turnRun) claudeLearnWindow(n int) {
	if n <= 0 || r.model.profile.ContextWindow > 0 {
		return
	}
	r.s.mu.Lock()
	r.s.windows[windowKey(r.model.profile)] = n
	r.s.mu.Unlock()
	r.cl.mu.Lock()
	same := r.model.window == n
	r.model.window = n
	r.cl.mu.Unlock()
	if same {
		return
	}
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return
	}
	msgs = live(msgs)
	u := contextUse(msgs, nil, r.model.name, n)
	r.account(msgs, u)
	r.emitContext(u)
}

// lineWriter режет поток на строки.
type lineWriter struct {
	line func([]byte)
	buf  []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		if line := bytes.TrimSpace(w.buf[:i]); len(line) > 0 {
			w.line(line)
		}
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

func (w *lineWriter) close() {
	if line := bytes.TrimSpace(w.buf); len(line) > 0 {
		w.line(line)
	}
	w.buf = nil
}

// claudeSummary — сводка диалога моделью claude без инструментов (сжатие, 6.4).
func (r *turnRun) claudeSummary(text string) (_ string, _ native.StreamUsage, resultErr error) {
	begin, part, end := r.summaryUsage()
	defer func() { end(resultErr) }()
	model := r.model.profile.Model
	if model == "" {
		model = "sonnet"
	}
	var out bytes.Buffer
	env := append(os.Environ(), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	args := []string{"-p", "--model", model, "--tools", "", "--strict-mcp-config",
		"--setting-sources", "", "--system-prompt", summaryPrompt, "--output-format", "json"}
	if r.model.profile.Effort != "" {
		args = append(args, "--effort", r.model.profile.Effort)
	}
	res, err := proc.RunObserved(r.ctx, r.model.repo, env, []byte(text), proc.DefaultGracePeriod, &out, begin, r.s.claudeBinary(r.model.profile), args...)
	var got struct {
		IsError bool               `json:"is_error"`
		Result  string             `json:"result"`
		Usage   native.StreamUsage `json:"usage"`
	}
	part("result", executor.ClaudeFields(out.Bytes()))
	if jErr := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &got); jErr != nil {
		msg := strings.TrimSpace(string(tail(res.Stderr, 2000)))
		if err != nil {
			return "", native.StreamUsage{}, fmt.Errorf("claude: %w: %s", err, msg)
		}
		return "", native.StreamUsage{}, fmt.Errorf("claude returned no result: %s", msg)
	}
	if got.IsError {
		return "", got.Usage, fmt.Errorf("claude: %s", got.Result)
	}
	return got.Result, got.Usage, nil
}
