package chat

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

// Роли агентов диалога.
const (
	RoleOrchestrator = "orchestrator"
	RoleExplore      = "explore"
)

// Состояния агента, которых нет у хода; остальные — history.TurnState.
const (
	AgentIdle    = "idle"
	AgentRunning = string(history.TurnRunning)
	AgentWaiting = "waiting" // ждёт человека
)

const (
	maxExploreTasks = 3
	exploreTimeout  = 10 * time.Minute
)

// AgentState — агент диалога для панели; 0 и "" — неизвестно.
type AgentState struct {
	ID           int64 // 0 — оркестратор
	Turn         int
	Role         string
	Title        string // поручение
	Model        string
	Paid         bool
	State        string
	Action       string // инструмент и его цель; пусто — ответ модели
	Result       string // ответ субагента или причина сбоя
	Context      ContextUse
	InputTokens  int
	OutputTokens int
	StartedAt    time.Time
	EndedAt      time.Time
}

// exploreSpec — поручение поиска субагентам.
var exploreSpec = tools.Spec{
	Name: "explore",
	Description: "Give up to three independent search tasks to read-only subagents that run in parallel on a free local model, each with its own context. " +
		"Use it when the answer needs reading many files: you get only their answers. A subagent does not see this dialogue, so put everything it needs into the prompt and say what to report.",
	InputSchema: json.RawMessage(`{"type":"object","properties":{"tasks":{"type":"array","minItems":1,"maxItems":3,"items":{"type":"object","properties":{` +
		`"title":{"type":"string","description":"a few words for the user"},"prompt":{"type":"string"}},"required":["title","prompt"]}}},"required":["tasks"]}`),
}

const explorePrompt = `You are a search subagent of the OpenFibe orchestrator. You can only read and search; do not try to change files.
Answer the task with facts from the code: name files and lines, quote only what matters. If you did not find something, say so.
Put the whole answer into the result of attempt_completion: the orchestrator sees nothing else.`

// scout — кому поручать поиск; пустое имя — некому.
type scout struct {
	name    string
	profile config.Profile
	slots   chan struct{} // заполняет openScout
}

// scoutOf берёт субагентам default_local, какой бы ни была модель оркестратора, а без
// годного default_local — единственный годный профиль конфига (warn-unavailable-helpers).
func scoutOf(cfg *config.Config) scout {
	if p := cfg.Profiles[cfg.DefaultLocal]; canScout(p) {
		return scout{name: cfg.DefaultLocal, profile: p}
	}
	var found []string
	for name, p := range cfg.Profiles {
		if canScout(p) {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return scout{}
	}
	return scout{name: found[0], profile: cfg.Profiles[found[0]]}
}

// canScout — на профиле могут работать субагенты поиска: бесплатный стенд с адресом.
func canScout(p config.Profile) bool {
	return p.Kind == config.KindLocalStand && p.Lane != config.LanePaid && strings.TrimSpace(p.BaseURL) != ""
}

// openScout узнаёт модель стенда и места на нём. Это делается при поручении, а не
// в начале хода: оркестратору на другой модели стенд может и не понадобиться.
func (s *Service) openScout(ctx context.Context, sc scout) (scout, error) {
	p, err := s.active(ctx, sc.profile)
	if err != nil {
		return scout{}, err
	}
	n := cmp.Or(max(p.OptimalJobs, 0), max(p.Models[p.Model].OptimalJobs, 0), maxExploreTasks)
	key := fmt.Sprintf("%s %d", p.BaseURL, n)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jobs[key] == nil {
		s.jobs[key] = make(chan struct{}, n)
	}
	return scout{name: sc.name, profile: p, slots: s.jobs[key]}, nil
}

// orchestrator — оркестратор диалога, только что загруженного из базы.
func orchestrator(turns []history.Turn) AgentState {
	a := AgentState{Role: RoleOrchestrator, State: AgentIdle}
	if len(turns) == 0 {
		return a
	}
	t := turns[len(turns)-1]
	a.Turn, a.State, a.StartedAt, a.EndedAt = t.Number, string(t.State), t.StartedAt, t.EndedAt
	if t.State == history.TurnRunning {
		a.State = AgentWaiting
	}
	return a
}

// firstText — первый текст содержимого.
func firstText(content json.RawMessage) string {
	if texts := textsOf(content); len(texts) > 0 {
		return texts[0]
	}
	return ""
}

// emitMain рассылает состояние оркестратора; d.mu взят.
func (s *Service) emitMain(d *dialog) {
	a := d.main
	s.emit(d, Event{Kind: EventAgent, Agent: &a})
}

// act записывает текущее действие оркестратора.
func (r *turnRun) act(action string) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	r.d.main.Action = action
	r.s.emitMain(r.d)
}

// account запоминает заполнение контекста и расход модели хода к этому шагу.
func (r *turnRun) account(msgs []history.Message, u ContextUse) {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	r.d.main.Context = u
	r.d.main.InputTokens, r.d.main.OutputTokens = tokensOf(msgs, r.model.name)
}

// tokensOf — расход модели в диалоге: вход вместе с кэшем и выход.
func tokensOf(msgs []history.Message, model string) (input, output int) {
	for _, m := range msgs {
		if m.Role == "assistant" && m.Model == model {
			input += m.InputTokens + m.CachedTokens
			output += m.OutputTokens
		}
	}
	return input, output
}

// agentStates собирает оркестратора и субагентов для снимка; paid — платная ли
// выбранная модель; d.mu взят.
func (s *Service) agentStates(ctx context.Context, d *dialog, st State, paid bool) ([]AgentState, error) {
	main := d.main
	// Идущий ход ведёт модель, с которой он начался, даже если уже выбрана другая.
	if d.turn == 0 || main.Model == "" {
		main.Model, main.Paid = st.Session.Model, paid
	}
	if main.Model == st.Session.Model {
		main.Context = st.Context
	}
	main.InputTokens, main.OutputTokens = tokensOf(st.Messages, main.Model)
	if i := slices.IndexFunc(st.Messages, func(m history.Message) bool { return m.Role == "user" && m.Turn == main.Turn }); main.Title == "" && i >= 0 {
		main.Title = firstText(st.Messages[i].Content)
	}
	out := []AgentState{main}
	agents, err := s.opts.Store.Agents(ctx, d.id)
	if err != nil {
		return nil, err
	}
	for _, a := range agents {
		// У работающего свежее то, что в памяти.
		if i := slices.IndexFunc(d.agents, func(x AgentState) bool { return x.ID == a.ID }); i >= 0 {
			out = append(out, d.agents[i])
			continue
		}
		out = append(out, agentState(a))
	}
	return out, nil
}

func agentState(a history.Agent) AgentState {
	return AgentState{ID: a.ID, Turn: a.Turn, Role: a.Role, Title: a.Title, Model: a.Model, State: string(a.State), Result: a.Result,
		Context: scoutUse(a.ContextUsed, a.Window), InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
		StartedAt: a.StartedAt, EndedAt: a.EndedAt}
}

func scoutUse(used, window int) ContextUse {
	return ContextUse{Used: used, Window: window, Threshold: window * compactAtPct / 100}
}

// AgentTranscript возвращает полный диалог законченного субагента.
func (s *Service) AgentTranscript(ctx context.Context, id string, agent int64) (json.RawMessage, error) {
	return s.opts.Store.AgentTranscript(ctx, id, agent)
}

// exploreTask — поручение субагенту.
type exploreTask struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

// explore исполняет поручения параллельно и возвращает ответы в порядке поручений.
func (r *turnRun) explore(input json.RawMessage) tools.Result {
	var in struct {
		Tasks []exploreTask `json:"tasks"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return tools.Result{Content: "invalid explore input: " + err.Error(), IsError: true}
	}
	if n := len(in.Tasks); n < 1 || n > maxExploreTasks {
		return tools.Result{Content: fmt.Sprintf("invalid explore input: from 1 to %d tasks are allowed, got %d", maxExploreTasks, n), IsError: true}
	}
	for i, t := range in.Tasks {
		if strings.TrimSpace(t.Title) == "" || strings.TrimSpace(t.Prompt) == "" {
			return tools.Result{Content: fmt.Sprintf("invalid explore input: task %d needs a title and a prompt", i+1), IsError: true}
		}
	}
	sc, err := r.s.openScout(r.ctx, r.model.scout)
	if err != nil {
		return tools.Result{Content: "explore failed: " + err.Error(), IsError: true}
	}
	answers := make([]string, len(in.Tasks))
	failed := make([]bool, len(in.Tasks))
	var wg sync.WaitGroup
	finish := func(i int, answer string, err error) {
		if err != nil {
			answer, failed[i] = "failed: "+err.Error(), true
		}
		answers[i] = fmt.Sprintf("## %s\n%s", in.Tasks[i].Title, answer)
	}
	for i, t := range in.Tasks {
		// Записи — до запуска: порядок агентов в диалоге совпадает с порядком поручений.
		row, err := r.addScout(sc, t)
		if err != nil {
			finish(i, "", err)
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			answer, err := r.exploreOne(sc, row)
			finish(i, answer, err)
		}()
	}
	wg.Wait()
	return tools.Result{Content: strings.Join(answers, "\n\n"), IsError: !slices.Contains(failed, false)}
}

// addScout записывает и показывает нового субагента.
func (r *turnRun) addScout(sc scout, t exploreTask) (history.Agent, error) {
	d := r.d
	d.mu.Lock()
	defer d.mu.Unlock()
	row, err := r.s.opts.Store.AddAgent(context.Background(), history.Agent{SessionID: d.id, Turn: r.turn,
		Role: RoleExplore, Title: t.Title, Prompt: t.Prompt, Model: sc.name, Window: max(sc.profile.ContextWindow, 0)})
	if err != nil {
		return history.Agent{}, err
	}
	live := agentState(row)
	d.agents = append(d.agents, live)
	r.s.emit(d, Event{Kind: EventAgent, Agent: &live})
	return row, nil
}

// exploreOne ведёт записанного субагента до его ответа.
func (r *turnRun) exploreOne(sc scout, row history.Agent) (string, error) {
	s, d := r.s, r.d
	res, err := r.runScout(sc, row)
	if errors.Is(context.Cause(r.ctx), ErrClosed) {
		return "", ErrClosed // прерванным его пометит Recover, как и ход
	}
	row.State, row.Result = history.TurnDone, res.ResultText
	switch {
	case r.ctx.Err() != nil:
		err = errStopped
		row.State = history.TurnStopped
	case err != nil:
	case res.TimedOut:
		err = fmt.Errorf("timed out after %s", exploreTimeout)
	case res.IsError:
		err = errors.New(cmp.Or(res.ResultText, "the subagent failed"))
	case strings.TrimSpace(res.ResultText) == "":
		err = errors.New("the subagent returned no answer")
	}
	if err != nil {
		row.Result = err.Error()
		if row.State == history.TurnDone {
			row.State = history.TurnFailed
		}
	}
	row.InputTokens, row.OutputTokens = res.InputTokens, res.OutputTokens
	transcript := res.FullOutput
	if len(transcript) == 0 {
		transcript = res.RawOutput
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.agents, func(x AgentState) bool { return x.ID == row.ID })
	row.ContextUsed, row.Window = d.agents[i].Context.Used, d.agents[i].Context.Window
	d.agents = slices.Delete(d.agents, i, i+1)
	row, fErr := s.opts.Store.FinishAgent(context.Background(), row, transcript)
	if fErr != nil {
		return "", errors.Join(err, fErr)
	}
	done := agentState(row)
	s.emit(d, Event{Kind: EventAgent, Agent: &done})
	s.emitUsage(d)
	return row.Result, err
}

// runScout ждёт свободного места и запускает субагента.
func (r *turnRun) runScout(sc scout, row history.Agent) (executor.ExecResult, error) {
	select {
	case sc.slots <- struct{}{}:
		defer func() { <-sc.slots }()
	case <-r.ctx.Done():
		return executor.ExecResult{}, r.ctx.Err()
	}
	// Место могло освободиться той же остановкой.
	if err := r.ctx.Err(); err != nil {
		return executor.ExecResult{}, err
	}
	// Ключ модели в учёте — имя профиля, как у строки агента в истории.
	prof := sc.profile
	if prof.Name == "" {
		prof.Name = sc.name
	}
	return r.s.opts.Explorer.Run(r.ctx, executor.ExecRequest{
		WorkDir: r.model.repo, Prompt: row.Prompt, SystemAppend: explorePrompt, Profile: prof,
		Mode: executor.ModeReadOnly, Timeout: exploreTimeout,
		OnProgress: func(p executor.AgentProgress) { r.scoutProgress(row.ID, p) },
		// Наблюдения расхода субагента (complete-token-accounting): свои попытки
		// с владельцем-агентом и ролью explorer.
		UsageSink: r.usageSink(), UsageOwner: fmt.Sprintf("agent-%d", row.ID), UsageRole: "explorer",
	})
}

// scoutProgress показывает шаг субагента.
func (r *turnRun) scoutProgress(id int64, p executor.AgentProgress) {
	d := r.d
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.agents, func(x AgentState) bool { return x.ID == id })
	if i < 0 {
		return
	}
	a := &d.agents[i]
	a.Action = strings.TrimSpace(p.Tool + " " + p.Target)
	a.Context = scoutUse(p.ContextUsed, p.Window)
	a.InputTokens, a.OutputTokens = p.InputTokens, p.OutputTokens
	live := *a
	r.s.emit(d, Event{Kind: EventAgent, Agent: &live})
}
