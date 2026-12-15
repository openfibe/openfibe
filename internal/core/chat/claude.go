package chat

// Ход с Claude (add-gui 6.3, design §6): claude ведёт свой цикл, а инструменты
// fibe получает от MCP-сервера хода. Вызовы идут через тот же exec, что у
// локальной модели: режимы, подтверждения, запрет секретов и снимки общие.
// Ответы модели и результаты инструментов пишутся в историю по мере хода.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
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

// maxPriorText — предел пересказа прежних ходов в первом сообщении новой сессии.
const maxPriorText = 400000

const claudeIntro = "This conversation started before this session: earlier turns, possibly with another model. " +
	"Here is the record so far; tool calls and their results are shown as text.\n\n--- record ---\n"

const claudeContinue = "Continue the work from this point."

var errDeclined = errors.New(declinedText)

// errCardLeft — claude перестал ждать ответа на карточку.
var errCardLeft = errors.New("claude stopped waiting for the answer")

// errNoClaudeSession — продолжить сессию claude не удалось: она не началась.
var errNoClaudeSession = errors.New("the claude session did not start")

// claudeWait — вызов claude ждёт ответа на карточку (вопрос, рой).
type claudeWait struct {
	id string // tool_use карточки
	ch chan claudeAnswer
}

// claudeAnswer — ответ на карточку для ждущего вызова; msg — записанный результат.
type claudeAnswer struct {
	content string
	isError bool
	msg     int64
	stop    bool  // ход кончается: человек отказался отвечать
	fail    error // ответ не записан: ход нельзя продолжать
}

// claudeRun — состояние одного запуска claude.
type claudeRun struct {
	link   history.ClaudeLink
	stop   context.CancelCauseFunc // снимает процесс
	calls  sync.Mutex              // вызовы инструментов идут по одному, как у локальной модели
	stderr []byte

	mu       sync.Mutex
	err      error // ход нельзя продолжать
	cond     *sync.Cond
	started  bool             // claude сообщил о начале сессии
	pending  *claudeMessage   // собираемый ответ модели
	recorded map[string]int64 // tool_use в истории → его сообщение
	answered map[string]bool  // вызовы с записанным результатом
	usage    native.StreamUsage
	flushed  claudeFlushed // последний записанный ответ API
	model    string        // имя модели у claude, для окна из итога
	steps    int
	limit    bool
	result   *claudeResult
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

// claudeWindow — окно модели claude: из профиля, иначе сообщённое claude прежде.
func (s *Service) claudeWindow(p config.Profile) int {
	if p.ContextWindow > 0 {
		return p.ContextWindow
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windows["claude "+p.Model]
}

// fingerprint — отпечаток системного промпта: другой промпт — новая сессия,
// claude записывает промпт один раз и при продолжении шлёт записанный.
func fingerprint(system string) string {
	sum := sha256.Sum256([]byte(system))
	return hex.EncodeToString(sum[:8])
}

func newSessionID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// claudeLoop ведёт ход с Claude; пустое состояние — ход ждёт ответа человека.
func (r *turnRun) claudeLoop() (history.TurnState, string) {
	state, reason, err := r.claudeOnce(false)
	if errors.Is(err, errNoClaudeSession) && r.ctx.Err() == nil {
		// Сессию продолжить не вышло (её удалили или claude обновился): новая.
		state, reason, err = r.claudeOnce(true)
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
	system := systemPrompt(r.model)
	prompt, images, link, resume, err := r.claudePlan(all, msgs, fingerprint(system), fresh)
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
	cl := &claudeRun{link: link, stop: stop, recorded: map[string]int64{}, answered: map[string]bool{}, steps: r.steps(msgs)}
	cl.cond = sync.NewCond(&cl.mu)
	r.cl, r.ctx = cl, runCtx
	defer func() { r.cl, r.ctx = nil, turnCtx }()

	env := append(os.Environ(),
		fmt.Sprintf("MCP_TOOL_TIMEOUT=%d", claudeCallTimeout.Milliseconds()),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	lines := &lineWriter{line: r.claudeLine}
	r.act("")
	res, runErr := proc.RunStream(runCtx, r.model.repo, env, stdin, proc.DefaultGracePeriod, lines,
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
	if state != history.TurnDone {
		err = errors.Join(err, r.s.opts.Store.DropClaudeLink(context.Background(), r.d.id))
	}
	return state, reason, err
}

func (r *turnRun) claudeOutcome(turnCtx, runCtx context.Context, resume bool, runErr error) (history.TurnState, string, error) {
	cl := r.cl
	cl.mu.Lock()
	started, result, limit, failed := cl.started, cl.result, cl.limit, cl.err
	cl.mu.Unlock()
	if failed == nil {
		failed = r.abort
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
		return history.TurnFailed, "claude stopped without a result: " + msg, nil
	}
	if result.isError {
		return history.TurnFailed, "claude: " + firstNonEmpty(result.text, result.subtype), nil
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

// claudePlan решает, продолжить ли сессию claude, и собирает первое сообщение.
// Продолжается сессия того же профиля и промпта, если ход с последним известным
// ей сообщением кончился успешно, после него в диалоге только новые сообщения
// человека и ничего из известного ей не откатили. Иначе — новая сессия: прежние
// ходы пересказаны текстом (§6).
func (r *turnRun) claudePlan(all, msgs []history.Message, fp string, fresh bool) (prompt string, images []json.RawMessage, link history.ClaudeLink, resume bool, err error) {
	ctx := context.Background()
	link, ok, err := r.s.opts.Store.ClaudeLink(ctx, r.d.id)
	if err != nil {
		return "", nil, link, false, err
	}
	ok = ok && !fresh && link.Model == r.model.name && link.Prompt == fp && link.Synced > 0 && !revertedSince(all, link)
	if ok {
		if ok, err = r.syncedDone(ctx, all, link.Synced); err != nil {
			return "", nil, link, false, err
		}
	}
	if ok {
		var texts []string
		plain := true
		for _, m := range msgs {
			if m.ID <= link.Synced {
				continue
			}
			if m.Role != "user" || hasResult(m.Content) {
				plain = false
				break
			}
			texts = append(texts, textsOf(m.Content)...)
			images = append(images, imageRefs(m.Content)...)
		}
		if plain && (len(texts) > 0 || len(images) > 0) {
			return strings.Join(texts, "\n\n"), images, link, true, nil
		}
		images = nil
	}
	link = history.ClaudeLink{SessionID: r.d.id, Model: r.model.name, Prompt: fp}
	for _, m := range all { // убранное до начала сессии ей неизвестно — его откаты не в счёт
		link.Reverts = max(link.Reverts, m.RevertedBy)
	}
	// Хвост — новые сообщения человека этого хода; всё до него — пересказ.
	cut := len(msgs)
	for cut > 0 {
		m := msgs[cut-1]
		if m.Role != "user" || m.Turn != r.turn || hasResult(m.Content) {
			break
		}
		cut--
	}
	var news []string
	for _, m := range msgs[cut:] {
		news = append(news, textsOf(m.Content)...)
		images = append(images, imageRefs(m.Content)...)
	}
	if cut == 0 {
		return strings.Join(news, "\n\n"), images, link, false, nil
	}
	request, _, err := r.assemble(msgs[:cut])
	if err != nil {
		return "", nil, link, false, err
	}
	prior := transcript(request)
	if len(prior) > maxPriorText {
		prior = "[earlier part omitted]\n\n" + prior[len(prior)-maxPriorText:]
	}
	text := claudeIntro + prior + "--- end of record ---\n\n"
	if len(news) > 0 {
		text += strings.Join(news, "\n\n")
	} else if len(images) == 0 {
		text += claudeContinue
	}
	return text, images, link, false, nil
}

// revertedSince — откат после начала сессии link убрал какое-то из известных ей
// сообщений. Номера откатов растут, так что более ранние — не больше link.Reverts.
func revertedSince(all []history.Message, link history.ClaudeLink) bool {
	return slices.ContainsFunc(all, func(m history.Message) bool {
		return m.ID <= link.Synced && m.RevertedBy > link.Reverts
	})
}

// syncedDone — ход с последним известным сессии сообщением кончился успешно.
// Сбой, остановка, предел шагов или падение приложения могли оборвать сессию
// claude посреди вызова, и она не знает записанного после него.
func (r *turnRun) syncedDone(ctx context.Context, all []history.Message, synced int64) (bool, error) {
	i := slices.IndexFunc(all, func(m history.Message) bool { return m.ID == synced })
	if i < 0 {
		return false, nil
	}
	turns, err := r.s.opts.Store.Turns(ctx, r.d.id)
	if err != nil {
		return false, err
	}
	for _, t := range turns {
		if t.Number == all[i].Turn {
			return t.State == history.TurnDone, nil
		}
	}
	return false, nil
}

// hasResult — в сообщении есть результат инструмента.
func hasResult(content json.RawMessage) bool {
	raw, _ := blocksOf(content)
	for _, b := range raw {
		var x block
		if json.Unmarshal(b, &x) == nil && x.Type == "tool_result" {
			return true
		}
	}
	return false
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
			cl.mu.Lock()
			cl.started = true
			cl.mu.Unlock()
			cl.mu.Lock()
			link := cl.link
			cl.mu.Unlock()
			if err := r.s.opts.Store.SetClaudeLink(context.Background(), link); err != nil {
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
		r.claudeAssistant(m)
	case "user":
		r.claudeResults(ev.Message)
	case "result":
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

// claudeFlush записывает собранный ответ модели в историю.
func (r *turnRun) claudeFlush() error {
	cl := r.cl
	cl.mu.Lock()
	p := cl.pending
	cl.pending = nil
	cl.mu.Unlock()
	// Снятый процесс ещё может допечатать ответ: после остановки он не в счёт.
	if p == nil || len(p.blocks) == 0 || r.ctx.Err() != nil {
		return nil
	}
	m := history.Message{Role: "assistant", Content: mustJSON(p.blocks), Model: r.model.name,
		InputTokens:  p.usage.InputTokens + p.usage.CacheCreationInputTokens,
		CachedTokens: p.usage.CacheReadInputTokens, OutputTokens: p.usage.OutputTokens}
	cl.mu.Lock()
	part := p.id != "" && p.id == cl.flushed.id
	if part {
		// Продолжение уже записанного ответа: вход и шаг посчитаны с первой частью.
		m.InputTokens, m.CachedTokens = 0, 0
		m.OutputTokens = max(m.OutputTokens-cl.flushed.out, 0)
		cl.flushed.out += m.OutputTokens
	} else {
		cl.flushed = claudeFlushed{id: p.id, out: m.OutputTokens}
	}
	cl.mu.Unlock()
	m, err := r.append(m)
	if err != nil {
		return err
	}
	cl.mu.Lock()
	for _, c := range callsOf(m.Content) {
		cl.recorded[c.ID] = m.ID
	}
	if !part {
		cl.steps++
	}
	limit := r.s.opts.MaxSteps > 0 && cl.steps >= r.s.opts.MaxSteps && len(callsOf(m.Content)) > 0
	cl.cond.Broadcast()
	cl.mu.Unlock()
	if err := r.claudeSynced(m.ID); err != nil {
		return err
	}
	if part {
		return r.claudeLimit(limit)
	}
	u := contextUse([]history.Message{m}, nil, r.model.name, r.model.window)
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return err
	}
	r.account(live(msgs), u)
	r.emitContext(u)
	return r.claudeLimit(limit)
}

// claudeLimit снимает claude, если ответов модели набралось до предела.
func (r *turnRun) claudeLimit(limit bool) error {
	cl := r.cl
	if limit {
		cl.mu.Lock()
		cl.limit = true
		cl.mu.Unlock()
		cl.stop(errors.New("step limit"))
	}
	return nil
}

// claudeSynced отмечает, что сессия claude знает диалог до сообщения id.
func (r *turnRun) claudeSynced(id int64) error {
	cl := r.cl
	cl.mu.Lock()
	cl.link.Synced = max(cl.link.Synced, id)
	link, started := cl.link, cl.started
	cl.mu.Unlock()
	if !started {
		return nil
	}
	return r.s.opts.Store.SetClaudeLink(context.Background(), link)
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
		cl.mu.Lock()
		done := cl.answered[x.ToolUseID]
		cl.answered[x.ToolUseID] = true
		cl.mu.Unlock()
		if done {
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
	r.s.windows["claude "+r.model.profile.Model] = n
	r.s.mu.Unlock()
	if r.model.window == n {
		return
	}
	r.model.window = n
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return
	}
	msgs = live(msgs)
	u := contextUse(msgs, nil, r.model.name, n)
	r.account(msgs, u)
	r.emitContext(u)
}

// mcpCall исполняет вызов инструмента от claude.
func (r *turnRun) mcpCall(ctx context.Context, c mcpserve.Call) mcpserve.Result {
	cl := r.cl
	if cl == nil {
		return mcpserve.Result{Content: "the turn is over", IsError: true}
	}
	cl.calls.Lock()
	defer cl.calls.Unlock()
	msg, ok := r.claudeRecorded(ctx, c.ToolUseID)
	if !ok {
		return mcpserve.Result{Content: "the call is not part of a model reply", IsError: true}
	}
	call := toolCall{ID: c.ToolUseID, Name: c.Name, Input: c.Input}
	// Место действия в истории — последнее записанное сообщение, как у локального цикла.
	cl.mu.Lock()
	r.last = max(msg, cl.link.Synced)
	cl.mu.Unlock()
	if c.Name == "ask_user" || c.Name == "start_swarm" {
		return r.claudeCard(ctx, call)
	}
	res, _ := r.exec(call)
	content, err := r.toolContent(call.ID, res)
	var saved history.Message
	if err == nil {
		saved, err = r.append(history.Message{Role: "user", Content: content})
	}
	cl.mu.Lock()
	cl.answered[call.ID] = true
	cl.mu.Unlock()
	if err == nil {
		err = r.claudeSynced(saved.ID)
	}
	if err != nil {
		cl.fail(err)
	}
	if r.abort != nil {
		cl.fail(r.abort)
	}
	r.act("")
	out := mcpserve.Result{Content: res.Content, IsError: res.IsError}
	if res.Image != nil {
		if r.imagesShown() {
			out.Image = &mcpserve.Image{MediaType: res.Image.MediaType, Data: res.Image.Data}
		} else {
			out.Content += "\n[the image is not shown: the current model does not accept images]"
		}
	}
	return out
}

// claudeCard показывает карточку и ждёт ответа на неё внутри вызова (§6).
func (r *turnRun) claudeCard(ctx context.Context, call toolCall) mcpserve.Result {
	cl := r.cl
	w := &claudeWait{id: call.ID, ch: make(chan claudeAnswer, 1)}
	r.d.mu.Lock()
	r.d.wait = w
	r.d.mu.Unlock()
	res, waits := r.exec(call)
	if !waits {
		r.d.mu.Lock()
		if r.d.wait == w {
			r.d.wait = nil
		}
		r.d.mu.Unlock()
		saved, err := r.append(history.Message{Role: "user", Content: resultContent(call.ID, res.Content, res.IsError)})
		if err == nil {
			err = r.claudeSynced(saved.ID)
		}
		if err != nil {
			cl.fail(err)
		}
		cl.mu.Lock()
		cl.answered[call.ID] = true
		cl.mu.Unlock()
		return mcpserve.Result{Content: res.Content, IsError: res.IsError}
	}
	select {
	case a := <-w.ch:
		cl.mu.Lock()
		cl.answered[call.ID] = true
		cl.mu.Unlock()
		if err := r.claudeSynced(a.msg); err != nil {
			cl.fail(err)
		}
		if a.fail != nil {
			cl.fail(a.fail)
		}
		if a.stop {
			cl.stop(errDeclined)
		}
		r.act("")
		return mcpserve.Result{Content: a.content, IsError: a.isError}
	case <-ctx.Done():
		r.d.mu.Lock()
		if r.d.wait == w {
			r.d.wait = nil
		}
		r.d.mu.Unlock()
		// claude бросил вызов: карточка открыта, ход ждёт ответа, а продолжит новая сессия.
		cl.stop(errCardLeft)
		return mcpserve.Result{Content: interruptedText, IsError: true}
	}
}

// claudeRecorded ждёт, пока tool_use вызова будет в истории; сообщение с ним.
func (r *turnRun) claudeRecorded(ctx context.Context, id string) (int64, bool) {
	if id == "" {
		return 0, false
	}
	cl := r.cl
	deadline := time.Now().Add(claudeRecordWait)
	wake := time.AfterFunc(claudeRecordWait, func() { cl.mu.Lock(); cl.cond.Broadcast(); cl.mu.Unlock() })
	defer wake.Stop()
	stopWake := context.AfterFunc(ctx, func() { cl.mu.Lock(); cl.cond.Broadcast(); cl.mu.Unlock() })
	defer stopWake()
	cl.mu.Lock()
	for {
		if msg, ok := cl.recorded[id]; ok {
			cl.mu.Unlock()
			return msg, true
		}
		if ctx.Err() != nil {
			cl.mu.Unlock()
			return 0, false
		}
		if !time.Now().Before(deadline) {
			// Ответ ещё не закончен, а вызов уже пришёл: записать то, что есть.
			pending := cl.pending != nil
			cl.mu.Unlock()
			if pending {
				if err := r.claudeFlush(); err != nil {
					cl.fail(err) // история не записана: ход продолжать нельзя
					return 0, false
				}
			}
			cl.mu.Lock()
			msg, ok := cl.recorded[id]
			cl.mu.Unlock()
			return msg, ok
		}
		cl.cond.Wait()
	}
}

// proceed продолжает ход после ответа на карточку: вызову claude, который её
// ждёт, отдаёт записанный результат, иначе запускает цикл; d.mu взят.
func (s *Service) proceed(d *dialog, toolUseID string, a claudeAnswer, model turnModel) {
	if w := d.wait; w != nil && w.id == toolUseID {
		d.wait = nil
		d.main.State = AgentRunning
		s.emitMain(d)
		w.ch <- a
		return
	}
	if a.stop {
		return
	}
	s.launch(d, model)
}

// failCard — ответ на карточку не записан: ход кончается сбоем; d.mu взят.
// Ход claude кончает его цикл, иначе — сразу.
func (s *Service) failCard(d *dialog, toolUseID string, err error) error {
	if w := d.wait; w != nil && w.id == toolUseID {
		d.wait = nil
		w.ch <- claudeAnswer{content: err.Error(), isError: true, fail: err}
		return nil
	}
	return s.finish(d, history.TurnFailed, err.Error())
}

// waitsFor — вызов claude ждёт ответа на карточку с этим tool_use; d.mu взят.
func (d *dialog) waitsFor(toolUseID string) bool {
	return d.wait != nil && d.wait.id == toolUseID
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
func (r *turnRun) claudeSummary(text string) (string, native.StreamUsage, error) {
	model := r.model.profile.Model
	if model == "" {
		model = "sonnet"
	}
	var out bytes.Buffer
	env := append(os.Environ(), "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	res, err := proc.RunStream(r.ctx, r.model.repo, env, []byte(text), proc.DefaultGracePeriod, &out,
		r.s.claudeBinary(r.model.profile), "-p", "--model", model, "--tools", "", "--strict-mcp-config",
		"--setting-sources", "", "--system-prompt", summaryPrompt, "--output-format", "json")
	var got struct {
		IsError bool               `json:"is_error"`
		Result  string             `json:"result"`
		Usage   native.StreamUsage `json:"usage"`
	}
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
