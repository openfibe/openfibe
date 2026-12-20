package chat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

const (
	compactAtPct     = 70 // порог: процент окна, как у native
	summarizeAbove   = 60 // после первой ступени больше — нужна сводка
	tailMessages     = 6  // последние сообщения остаются дословно
	maxSummaryTokens = 8192
	windowTimeout    = 3 * time.Second
)

// summaryMark — начало сообщения со сводкой прежней части диалога.
const summaryMark = "[Summary of the earlier part of the dialogue]\n"

const summaryPrompt = `You compress the history of a dialogue between a user and a coding agent, so that the agent can continue the work without the history.
Write a summary in the language of the user. Keep: what the user wants and every decision and restriction they stated; what has been done, with file paths; facts found in the code that are still needed; commands that were run and their outcome; what is unfinished and the next step.
Do not invent anything. Do not call tools. Answer with the summary only.`

// ErrNothingToCompact — в диалоге нечего сокращать.
var ErrNothingToCompact = errors.New("nothing to compact")

// ContextUse — заполнение контекста модели; 0 — неизвестно.
type ContextUse struct {
	Used       int
	Window     int
	Threshold  int
	Compacting bool // идёт сжатие
}

// Percent — заполненная доля окна; false — занятое или окно неизвестны.
func (u ContextUse) Percent() (int, bool) {
	if u.Used <= 0 || u.Window <= 0 {
		return 0, false
	}
	return u.Used * 100 / u.Window, true
}

// contextUse считает заполнение по учёту самой модели: её последний ответ,
// данный после последнего сжатия.
func contextUse(msgs []history.Message, compactions []history.Compaction, model string, window int) ContextUse {
	u := ContextUse{Window: window, Threshold: window * compactAtPct / 100}
	for _, m := range slices.Backward(msgs) {
		if n := len(compactions); n > 0 && !m.CreatedAt.After(compactions[n-1].CreatedAt) {
			break
		}
		if m.Role == "assistant" && m.InputTokens+m.CachedTokens > 0 {
			if m.Model == model {
				u.Used = m.InputTokens + m.CachedTokens + m.OutputTokens
			}
			break
		}
	}
	return u
}

// active дополняет профиль без model активной моделью стенда, как fibe run.
func (s *Service) active(ctx context.Context, p config.Profile) (config.Profile, error) {
	if p.Model != "" {
		return p, nil
	}
	res, err := stand.NewClient(nil).Probe(ctx, p)
	if err != nil {
		return p, fmt.Errorf("%w: %w", run.ErrStandUnavailable, err)
	}
	p.Model = res.ModelID
	if !res.FamilyInferred && res.Family != "" {
		p.Family = res.Family
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.served[p.BaseURL] = p.Model
	return p, nil
}

// window возвращает окно модели: из профиля, иначе от сервера (удачный ответ запоминается).
func (s *Service) window(ctx context.Context, p config.Profile) int {
	if isExternal(p) {
		return s.claudeWindow(p)
	}
	// Сервис по API окно не сообщает, а ключ на /v1/models отдавать незачем.
	if p.ContextWindow > 0 || p.Kind == config.KindAPI {
		return p.ContextWindow
	}
	key := p.BaseURL + " " + p.Model
	s.mu.Lock()
	n := s.windows[key]
	s.mu.Unlock()
	if n > 0 {
		return n
	}
	if n = serverWindow(ctx, p); n > 0 {
		s.mu.Lock()
		s.windows[key] = n
		s.mu.Unlock()
	}
	return n
}

// serverWindow спрашивает окно у сервера; 0 — не сообщил.
func serverWindow(ctx context.Context, p config.Profile) int {
	ctx, cancel := context.WithTimeout(ctx, windowTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(p.BaseURL, "/")+"/v1/models", nil)
	if err != nil {
		return 0
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var list struct {
		Data []struct {
			ID   string `json:"id"`
			Meta struct {
				NCtx int `json:"n_ctx"`
			} `json:"meta"`
		} `json:"data"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&list) != nil {
		return 0
	}
	for _, m := range list.Data {
		// Сервер одной модели имя в запросе не проверяет, поэтому подходит и единственная.
		if m.ID == p.Model || len(list.Data) == 1 {
			return max(m.Meta.NCtx, 0)
		}
	}
	return 0
}

// known — окно выбранной модели без обращения к серверу и платная ли она.
func (s *Service) known(ctx context.Context, id string) (window int, paid bool) {
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return 0, false
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return 0, false
	}
	p, ok := cfg.Profiles[x.Model]
	paid = p.Lane == config.LanePaid
	if !ok || p.ContextWindow > 0 {
		return p.ContextWindow, paid
	}
	if isExternal(p) {
		return s.claudeWindow(p), paid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.windows[p.BaseURL+" "+cmp.Or(p.Model, s.served[p.BaseURL])], paid
}

func (r *turnRun) emitContext(u ContextUse) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	r.s.emit(r.d, Event{Kind: EventContext, Context: &u})
	r.d.main.Context = u
	r.s.emitMain(r.d)
}

// tooLong — сервер отказал, потому что запрос не помещается в окно.
func tooLong(err error) bool {
	var m *native.ModelError
	if !errors.As(err, &m) {
		return false
	}
	text := strings.ToLower(m.Message)
	return slices.ContainsFunc([]string{"context window", "context length", "context size", "prompt is too long",
		"context_length_exceeded", "too many tokens", "input token count"},
		func(s string) bool { return strings.Contains(text, s) })
}

// assemble собирает запрос — последнее сжатие и сообщения после него — и считает
// заполнение контекста.
func (r *turnRun) assemble(msgs []history.Message) ([]native.Message, ContextUse, error) {
	all, err := r.s.opts.Store.Compactions(context.Background(), r.d.id)
	if err != nil {
		return nil, ContextUse{}, err
	}
	all = liveCompactions(all)
	rest := msgs
	if n := len(all); n > 0 {
		var packed []native.Message
		if err := json.Unmarshal(all[n-1].Content, &packed); err != nil {
			return nil, ContextUse{}, fmt.Errorf("read compaction: %w", err)
		}
		rest = nil
		for _, m := range packed {
			rest = append(rest, history.Message{Role: m.Role, Content: m.Content})
		}
		for _, m := range msgs {
			if m.ID > all[n-1].UpTo {
				rest = append(rest, m)
			}
		}
	}
	r.d.mu.Lock()
	through := r.d.thinkingThrough
	r.d.mu.Unlock()
	request, err := modelMessages(rest, r.model.name, through)
	return request, contextUse(msgs, all, r.model.name, r.model.window), err
}

// request — запрос очередного шага; при заполнении выше порога история сначала сжимается.
func (r *turnRun) request(msgs []history.Message) ([]native.Message, error) {
	request, u, err := r.assemble(msgs)
	if err != nil {
		return nil, err
	}
	r.account(msgs, u)
	if u.Window == 0 || u.Used <= u.Threshold {
		return request, nil
	}
	out, err := r.compact(msgs, request, r.estimate(request, u)*100 > u.Window*summarizeAbove)
	if errors.Is(err, ErrNothingToCompact) {
		return request, nil
	}
	return out, err
}

// estimate — сколько токенов займёт запрос после первой ступени.
func (r *turnRun) estimate(request []native.Message, u ContextUse) int {
	return int(float64(u.Used) * float64(size(native.CondenseMessages(request))) / float64(size(request)))
}

func size(msgs []native.Message) int {
	n := 0
	for _, m := range msgs {
		n += len(m.Content) + imageWeight*bytes.Count(m.Content, []byte(`"type":"image"`))
	}
	return max(n, 1)
}

// compact сжимает запрос, собранный из msgs, и записывает сжатие; summarize — и вторая ступень.
func (r *turnRun) compact(msgs []history.Message, request []native.Message, summarize bool) ([]native.Message, error) {
	u := ContextUse{Window: r.model.window, Threshold: r.model.window * compactAtPct / 100}
	busy := u
	busy.Compacting = true
	r.emitContext(busy)
	defer r.emitContext(u)

	out := native.CondenseMessages(request)
	c := history.Compaction{SessionID: r.d.id, UpTo: msgs[len(msgs)-1].ID, Manual: r.manual}
	if summarize {
		short, spent, err := r.summarize(out)
		if !errors.Is(err, ErrNothingToCompact) {
			// Сводку делала модель: её расход — в учёт (6.4), удалась она или нет.
			c.Model, c.Paid = r.model.name, r.model.profile.Lane == config.LanePaid
			c.InputTokens = spent.InputTokens + spent.CacheCreationInputTokens + spent.CacheReadInputTokens
			c.OutputTokens = spent.OutputTokens
			if err != nil {
				return nil, errors.Join(err, r.spentInVain(c))
			}
			out = short
		}
	}
	if size(out) >= size(request) {
		return nil, errors.Join(ErrNothingToCompact, r.spentInVain(c))
	}
	c.Content = mustJSON(out)
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	c, err := r.s.opts.Store.AddCompaction(context.Background(), c)
	if err != nil {
		return nil, err
	}
	r.s.emit(r.d, Event{Kind: EventCompaction, Compaction: &c})
	r.s.emitUsage(r.d)
	if isExternal(r.model.profile) {
		// Сжатие нужно, чтобы следующий ход начал сессию с пересказом покороче.
		if err := r.s.opts.Store.DropClaudeLink(context.Background(), r.d.id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// vainContent — содержимое записи о сводке, которая не пригодилась: у удавшегося
// сжатия сообщения есть всегда.
const vainContent = "[]"

// vain — запись держит только расход: историю она не сжимает.
func vain(c history.Compaction) bool { return string(c.Content) == vainContent }

// spentInVain записывает расход сводки, которая сорвалась или ничего не сжала;
// модель не звали — записывать нечего.
func (r *turnRun) spentInVain(c history.Compaction) error {
	if c.Model == "" {
		return nil
	}
	c.Content = json.RawMessage(vainContent)
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	if r.d.deleted {
		return nil
	}
	if _, err := r.s.opts.Store.AddCompaction(context.Background(), c); err != nil {
		return err
	}
	r.s.emitUsage(r.d)
	return nil
}

func (r *turnRun) band() executor.Band {
	if r.model.profile.Lane == config.LanePaid {
		return executor.BandPaid
	}
	return executor.BandFree
}
func (r *turnRun) trackUsage(role string) func(native.StreamAttempt) {
	owner := fmt.Sprintf("turn-%d", r.turn)
	if role == "compaction" {
		owner = r.compactionOwner
	}
	return native.TrackUsage(r.usageSink(), owner, role, r.model.name, r.band())
}

// summarize заменяет всё, кроме хвоста, сводкой той же модели.
func (r *turnRun) summarize(request []native.Message) ([]native.Message, native.StreamUsage, error) {
	var spent native.StreamUsage
	tail := max(len(request)-tailMessages, 0)
	for tail < len(request) && request[tail].Role != "assistant" {
		tail++
	}
	head := request[:tail]
	if len(head) < 2 {
		return nil, spent, ErrNothingToCompact
	}
	prev, err := r.s.opts.Store.Compactions(r.ctx, r.d.id)
	if err != nil {
		return nil, spent, err
	}
	r.compactionOwner = fmt.Sprintf("summary-%d", len(prev)+1)
	var summary string
	if isExternal(r.model.profile) {
		ask := r.claudeSummary
		if isCodex(r.model.profile) {
			ask = r.codexSummary
		}
		text, u, err := ask(transcript(head))
		if err != nil {
			return nil, u, fmt.Errorf("summarize the dialogue: %w", err)
		}
		summary, spent = strings.TrimSpace(text), u
	} else {
		reply, err := r.s.opts.Client.Send(r.ctx, r.model.stream(native.StreamRequest{
			OnAttempt: r.trackUsage("compaction"), MaxTokens: maxSummaryTokens, System: summaryPrompt,
			Messages: []native.Message{{Role: "user", Content: textContent(transcript(head))}},
		}), nil)
		if err != nil {
			return nil, spent, fmt.Errorf("summarize the dialogue: %w", err)
		}
		summary, spent = strings.TrimSpace(strings.Join(textsOf(reply.Content), "\n")), reply.Usage
	}
	if summary == "" {
		return nil, spent, errors.New("summarize the dialogue: the model returned no text")
	}
	blocks := []map[string]string{{"type": "text", "text": summaryMark + summary}}
	if !slices.ContainsFunc(request[tail:], func(m native.Message) bool { return len(userTexts(m)) > 0 }) {
		// Задача пользователя остаётся дословно: она не должна зависеть от сводки.
		for _, m := range slices.Backward(head) {
			if texts := userTexts(m); len(texts) > 0 {
				for _, t := range texts {
					blocks = append(blocks, map[string]string{"type": "text", "text": t})
				}
				break
			}
		}
	}
	return append([]native.Message{{Role: "user", Content: mustJSON(blocks)}}, request[tail:]...), spent, nil
}

// userTexts — тексты пользователя в сообщении; сводка прежнего сжатия не в счёт.
func userTexts(m native.Message) []string {
	if m.Role != "user" {
		return nil
	}
	return slices.DeleteFunc(textsOf(m.Content), func(t string) bool { return strings.HasPrefix(t, summaryMark) })
}

// textsOf возвращает тексты блоков text.
func textsOf(content json.RawMessage) []string {
	raw, _ := blocksOf(content)
	var out []string
	for _, b := range raw {
		var x struct{ Type, Text string }
		if json.Unmarshal(b, &x) == nil && x.Type == "text" {
			out = append(out, x.Text)
		}
	}
	return out
}

// contentTexts — тексты блоков и отметки картинок (содержимое tool_result).
func contentTexts(content json.RawMessage) []string {
	raw, _ := blocksOf(content)
	var out []string
	for _, b := range raw {
		var x struct{ Type, Text string }
		if json.Unmarshal(b, &x) != nil {
			continue
		}
		switch x.Type {
		case "text":
			out = append(out, x.Text)
		case "image":
			out = append(out, imageMark(b))
		}
	}
	return out
}

// transcript — диалог простым текстом: сводке не нужны блоки инструментов.
func transcript(msgs []native.Message) string {
	var b strings.Builder
	contents := make([]json.RawMessage, len(msgs))
	for i, m := range msgs {
		contents[i] = m.Content
	}
	found := searchResults(contents)
	for _, m := range msgs {
		raw, _ := blocksOf(m.Content)
		for _, x := range raw {
			var v struct {
				Type, Text, Name string
				Input, Content   json.RawMessage
			}
			if json.Unmarshal(x, &v) != nil {
				continue
			}
			switch v.Type {
			case "text":
				fmt.Fprintf(&b, "%s: %s\n\n", strings.ToUpper(m.Role), v.Text)
			case "tool_use":
				fmt.Fprintf(&b, "TOOL CALL %s %s\n\n", v.Name, v.Input)
			case "server_tool_use": // поиск пересказу — текстом (chat-web §5)
				var s searchBlock
				_ = json.Unmarshal(x, &s)
				fmt.Fprintf(&b, "%s: %s\n\n", strings.ToUpper(m.Role), searchLine(s, found))
			case "image":
				fmt.Fprintf(&b, "%s: %s\n\n", strings.ToUpper(m.Role), imageMark(x))
			case "tool_result":
				var text string
				if json.Unmarshal(v.Content, &text) != nil {
					text = strings.Join(contentTexts(v.Content), "\n")
				}
				fmt.Fprintf(&b, "TOOL RESULT: %s\n\n", text)
			}
		}
	}
	return b.String()
}

// Compact сжимает историю между ходами, обеими ступенями сразу.
func (s *Service) Compact(ctx context.Context, id string) error {
	model, err := s.model(ctx, id)
	if err != nil {
		return fmt.Errorf("compact the dialogue: %w", err)
	}
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	if d.busy() {
		d.mu.Unlock()
		return fmt.Errorf("compact the dialogue: %w", history.ErrTurnRunning)
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		d.mu.Unlock()
		return ErrClosed
	}
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer context.AfterFunc(s.base, func() { cancel(ErrClosed) })()
	done := make(chan struct{})
	// Ждавшее после остановки или сбоя сжатие не отправляет: его отпустит новый Send.
	d.cancel, d.done, d.compacting, d.hold = cancel, done, true, true
	d.mu.Unlock()

	r := &turnRun{s: s, d: d, ctx: runCtx, model: model, manual: true}
	err = r.compactAll()
	r.flushJournalErrs()
	if runCtx.Err() != nil {
		err = context.Cause(runCtx)
	}

	d.mu.Lock()
	d.cancel, d.compacting = nil, false
	next := len(d.queue) > 0
	close(done)
	if d.follow.State == "active" {
		d.hold = false
		if !next {
			s.wakeFollow(d)
		}
	}
	d.mu.Unlock()
	if next {
		s.sendQueue(d)
	}
	if err != nil {
		return fmt.Errorf("compact the dialogue: %w", err)
	}
	return nil
}

func (r *turnRun) compactAll() error {
	msgs, err := r.s.opts.Store.Messages(context.Background(), r.d.id)
	if err != nil {
		return err
	}
	if msgs = live(msgs); len(msgs) == 0 {
		return ErrNothingToCompact
	}
	request, _, err := r.assemble(msgs)
	if err != nil {
		return err
	}
	if r.model.profile.Lane == config.LanePaid {
		r.d.mu.Lock()
		if f := r.d.follow; f.Enabled() {
			f.Spent++
			err = r.s.saveFollow(r.d, f)
		}
		r.d.mu.Unlock()
		if err != nil {
			return err
		}
	}
	_, err = r.compact(msgs, request, true)
	return err
}

// Начало и итог внешней сводки ограничены видимостью CLI.
func (r *turnRun) summaryUsage() (func(), func(string, executor.UsageFields), func(error)) {
	sink := r.usageSink()
	var a executor.Attempt
	if sink != nil {
		a = sink.Plan(r.compactionOwner, "compaction", r.model.name, r.band())
	}
	sent := false
	begin := func() {
		if sink != nil {
			sent = true
			sink.ConfirmSent(a)
		}
	}
	seq := 0
	// Снимки с одним id ответа заменяют друг друга: повтор события не удваивает расход.
	part := func(reply string, u executor.UsageFields) {
		if !sent {
			return
		}
		seq++
		if reply == "" {
			reply = "reply"
		}
		sink.Observe(a, executor.Observation{EventID: fmt.Sprint(seq), Version: seq, Reply: reply, Semantics: executor.UsageSnapshot, Usage: u, Inexact: true})
	}
	return begin, part, func(err error) {
		if sink == nil {
			return
		}
		if !sent {
			sink.Cancel(a)
			return
		}
		if seq == 0 {
			sink.Observe(a, executor.Observation{Inexact: true})
		}
		if err != nil {
			reason := executor.GapAPIError
			if errors.Is(err, context.Canceled) {
				reason = executor.GapCancelled
			}
			if errors.Is(err, context.DeadlineExceeded) {
				reason = executor.GapTimedOut
			}
			sink.NoteGap(a, reason)
		}
		sink.Finish(a)
	}
}
