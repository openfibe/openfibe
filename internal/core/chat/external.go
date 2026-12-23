package chat

// Общая часть хода с внешней программой (codex-subscription 4.1, design §7):
// выбор «продолжить или начать заново» с пересказом, вызов инструмента через
// exec, ожидание карточки, запись и отметка «сессия знает до». Разбор потока
// и запуск остаются у каждого движка свои.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// maxPriorText — предел пересказа прежних ходов в первом сообщении новой сессии.
const maxPriorText = 400000

const claudeIntro = "This conversation started before this session: earlier turns, possibly with another model. " +
	"Here is the record so far; tool calls and their results are shown as text.\n\n--- record ---\n"

const claudeContinue = "Continue the work from this point."

var errDeclined = errors.New(declinedText)

// errCardLeft — claude перестал ждать ответа на карточку.
var errCardLeft = errors.New("claude stopped waiting for the answer")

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

// claim занимает запись результата вызова id: пишет тот, кто успел первым, — fibe,
// исполняющая вызов, или разбор потока, где программа сама закончила его.
func (cl *claudeRun) claim(id string) bool {
	cl.mu.Lock()
	defer cl.mu.Unlock()
	if cl.answered[id] {
		return false
	}
	cl.answered[id] = true
	return true
}

// fingerprint — отпечаток системного промпта: другой промпт — новая сессия,
// claude записывает промпт один раз и при продолжении шлёт записанный.
func fingerprint(system string) string {
	sum := sha256.Sum256([]byte(system))
	return hex.EncodeToString(sum[:8])
}

// claudePlan решает, продолжить ли сессию claude, и собирает первое сообщение.
// Продолжается сессия того же профиля и промпта, если ход с последним известным
// ей сообщением кончился успешно, после него в диалоге только новые сообщения
// человека и ничего из известного ей не откатили. Иначе — новая сессия: прежние
// ходы пересказаны текстом (§6).
func (r *turnRun) claudePlan(all, msgs []history.Message, fp string, fresh bool) (prompt string, images []json.RawMessage, link history.ClaudeLink, resume bool, err error) {
	ctx := context.Background()
	// Прогресс и версия политики не меняют отпечаток сессии.
	if r.model.task.TaskID != 0 {
		fp = fingerprint(fmt.Sprintf("%s/task/%d", fp, r.model.task.TaskID))
	}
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

// isIndependentToolCall — чтение, которое не меняет копию и может идти
// параллельно с ожидающим разрешения изменяющим вызовом.
func isIndependentToolCall(name string) bool {
	switch name {
	case "read_file", "grep", "glob", "explore":
		return true
	}
	return false
}

// mcpCall исполняет вызов инструмента от claude.
func (r *turnRun) mcpCall(ctx context.Context, c mcpserve.Call) mcpserve.Result {
	cl := r.cl
	if cl == nil {
		return mcpserve.Result{Content: "the turn is over", IsError: true}
	}
	call := toolCall{ID: c.ToolUseID, Name: c.Name, Input: c.Input}
	var msg int64
	if cl.program == "codex" {
		// Пока ID не подтверждён, вызов не занимает очередь и доступ к файлам.
		var ok bool
		msg, ok = r.claudeRecorded(ctx, c.ToolUseID)
		if !ok {
			return mcpserve.Result{Content: "the call is not part of a model reply", IsError: true}
		}
	}
	note := r.startReading(call)
	// Изменяющие вызовы идут по очереди ворот, и ожидание разрешения входит
	// в это владение; независимые чтения ворот не ждут.
	if !isIndependentToolCall(c.Name) {
		end := tooldiag.Begin(ctx, r.diagSink(), "call_lock")
		release, ok := cl.acquireWrite(ctx)
		if !ok {
			end(tooldiag.OutcomeCancelled)
			return mcpserve.Result{Content: "the call is already finished", IsError: true}
		}
		end(tooldiag.OutcomeOK)
		defer release()

		// Получение ворот может совпасть с отменой HTTP: исполнение до
		// записи в историю ещё не начато, поэтому отменённый вызов не
		// исполняется — ворота освобождаются defer-ом, ход не отменяется.
		if ctx.Err() != nil {
			return mcpserve.Result{Content: "the call is already finished", IsError: true}
		}
	}
	defer cl.lockAccess(c.Name)()
	if cl.program != "codex" {
		var ok bool
		msg, ok = r.claudeRecorded(ctx, c.ToolUseID)
		if !ok {
			return mcpserve.Result{Content: "the call is not part of a model reply", IsError: true}
		}
	}
	// Отмена HTTP во время ожидания записи сообщения: claim ещё не занят,
	// поэтому результат не теряется — его запишет разбор потока.
	if ctx.Err() != nil || r.ctx.Err() != nil {
		return mcpserve.Result{Content: "the call is already finished", IsError: true}
	}
	// Программа не дождалась вызова, пока он стоял в очереди: исполнять его уже нельзя.
	if !cl.claim(c.ToolUseID) {
		return mcpserve.Result{Content: "the call is already finished", IsError: true}
	}
	// Место действия в истории — последнее записанное сообщение, как у локального цикла.
	cl.mu.Lock()
	synced := cl.link.Synced
	cl.mu.Unlock()
	r.maxLast(max(msg, synced))
	if c.Name == "stop_swarm" || c.Name == "ask_user" || c.Name == "start_swarm" {
		return r.claudeCard(ctx, call)
	}
	// Исполнение живёт в контексте хода; HTTP-контекст уходит только в
	// привязку вызова: отмена ожидания разрешения не отменяет исполнение.
	execCtx := withCallIdentity(r.ctx, call.ID, call.Name, msg, ctx)
	if turn, id := tooldiag.CallOf(ctx); id != "" {
		execCtx = tooldiag.WithCall(execCtx, turn, id)
		defer r.observeExecution(execCtx, id)()
	}
	res, _ := r.execContext(execCtx, call)
	content, err := r.toolContent(call.ID, res, note)
	var saved history.Message
	if err == nil {
		saved, err = r.append(history.Message{Role: "user", Content: content})
	}
	if err == nil {
		err = r.claudeSynced(saved.ID)
	}
	if err != nil {
		cl.fail(err)
	}
	if abort := r.abortFor(execCtx); abort != nil {
		cl.fail(abort)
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
	if out.Image != nil {
		out.AfterImage = strings.TrimSpace(note)
	} else {
		out.Content += note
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
		r.act("")
		return mcpserve.Result{Content: res.Content, IsError: res.IsError}
	}
	select {
	case a := <-w.ch:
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

// registerCalls будит MCP после записи в БД, до рассылки событий и расчёта расхода.
func (cl *claudeRun) registerCalls(m history.Message) {
	calls := callsOf(m.Content)
	if len(calls) == 0 {
		return
	}
	cl.mu.Lock()
	defer cl.mu.Unlock()
	for _, c := range calls {
		cl.recorded[c.ID] = m.ID
		if cl.program == "codex" {
			if cl.registeredAt == nil {
				cl.registeredAt = make(map[string]time.Time)
			}
			cl.registeredAt[c.ID] = time.Now()
		}
	}
	cl.cond.Broadcast()
}

// claudeRecorded ждёт, пока tool_use вызова будет в истории; сообщение с ним.
func (r *turnRun) claudeRecorded(ctx context.Context, id string) (int64, bool) {
	if id == "" {
		return 0, false
	}
	cl := r.cl
	// У Codex HTTP и item/started идут независимо. Пустой pending
	// не означает, что событие вызова отсутствует в потоке.
	codex := cl.program == "codex"
	request := ctx
	var until time.Time
	if codex {
		until = time.Now().Add(time.Minute)
		wait, cancel := context.WithDeadline(ctx, until)
		stop := context.AfterFunc(r.ctx, cancel)
		defer stop()
		defer cancel()
		ctx = wait
	}
	var wake *time.Timer
	defer func() { wake.Stop() }()
	arm := func(d time.Duration) {
		// Просыпает waiters по истечении срока; запись ответа будит cond сама.
		if wake != nil {
			wake.Stop()
		}
		wake = time.AfterFunc(d, func() { cl.mu.Lock(); cl.cond.Broadcast(); cl.mu.Unlock() })
	}
	deadline := time.Now().Add(claudeRecordWait)
	arm(claudeRecordWait)
	stopWake := context.AfterFunc(ctx, func() { cl.mu.Lock(); cl.cond.Broadcast(); cl.mu.Unlock() })
	defer stopWake()
	graceUsed := false
	cl.mu.Lock()
	for {
		if request.Err() != nil || (codex && r.ctx.Err() != nil) {
			cl.mu.Unlock()
			return 0, false
		}
		if msg, ok := cl.recorded[id]; ok {
			late := codex && !cl.registeredAt[id].Before(until)
			cl.mu.Unlock()
			if late {
				return 0, false
			}
			return msg, true
		}
		if codex && !time.Now().Before(until) {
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
				// Запись будит cond; дождаться её, а не возвращаться до записи:
				// у параллельных вызовов flush может делать не этот waiter.
				deadline = time.Now().Add(claudeRecordWait)
				arm(claudeRecordWait)
				cl.mu.Lock()
				continue
			}
			// pending пуст: запись, возможно, делает другой waiter. Один раз
			// ждём её пробуждения; после этого вызова в истории нет.
			if codex || !graceUsed {
				graceUsed = true
				deadline = time.Now().Add(claudeRecordWait)
				arm(claudeRecordWait)
				cl.mu.Lock()
				continue
			}
			return 0, false
		}
		cl.cond.Wait()
	}
}

// claudeFlush записывает собранный ответ модели в историю.
func (r *turnRun) claudeFlush() error {
	cl := r.cl
	cl.mu.Lock()
	p := cl.pending
	cl.pending = nil
	cl.mu.Unlock()
	return r.claudeRecord(p, false)
}

// claudeRecord записывает ответ модели p или его часть.
func (r *turnRun) claudeRecord(p *claudeMessage, keepText bool) error {
	cl := r.cl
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
	r.d.mu.Lock()
	m, err := r.s.recordMessage(r.d, m, keepText, cl.registerCalls)
	r.d.mu.Unlock()
	if err != nil {
		return err
	}
	cl.mu.Lock()
	if !part && !cl.counted {
		cl.steps++
	}
	window := r.model.window
	limit := r.s.opts.MaxSteps > 0 && cl.steps >= r.s.opts.MaxSteps && len(callsOf(m.Content)) > 0
	cl.cond.Broadcast()
	cl.mu.Unlock()
	if err := r.claudeSynced(m.ID); err != nil {
		return err
	}
	if part {
		return r.claudeLimit(limit)
	}
	u := contextUse([]history.Message{m}, nil, r.model.name, window)
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return err
	}
	r.account(live(msgs), u)
	r.emitContext(u)
	return r.claudeLimit(limit)
}

// claudeLimit снимает программу, если ответов модели набралось до предела.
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
// Обновление памяти и запись в историю идут под linkMu: два параллельных
// вызова не запишут более ранний Synced поверх уже записанного большего.
func (r *turnRun) claudeSynced(id int64) error {
	cl := r.cl
	cl.linkMu.Lock()
	defer cl.linkMu.Unlock()
	cl.mu.Lock()
	cl.link.Synced = max(cl.link.Synced, id)
	link, started := cl.link, cl.started
	cl.mu.Unlock()
	if !started {
		return nil
	}
	return r.s.opts.Store.SetClaudeLink(context.Background(), link)
}

// proceed продолжает ход после ответа на карточку: вызову claude, который её
// ждёт, отдаёт записанный результат, иначе запускает цикл; d.mu взят.
func (s *Service) proceed(d *dialog, toolUseID string, a claudeAnswer, model turnModel) error {
	if w := d.wait; w != nil && w.id == toolUseID {
		d.wait = nil
		d.main.State = AgentRunning
		s.emitMain(d)
		w.ch <- a
		return nil
	}
	if a.stop {
		return nil
	}
	if model.task.TaskID != 0 {
		if err := s.opts.Store.RecordContinuation(context.Background(), d.id, d.turn, model.profile.Family); err != nil {
			return errors.Join(err, s.finish(d, history.TurnFailed, err.Error()))
		}
	}
	s.launch(d, model)
	return nil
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

// lockAccess защищает исполнение, очередь изменений остаётся отдельной.
func (cl *claudeRun) lockAccess(name string) func() {
	if isIndependentToolCall(name) {
		cl.access.RLock()
		return cl.access.RUnlock
	}
	cl.access.Lock()
	return cl.access.Unlock
}
