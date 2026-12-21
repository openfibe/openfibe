package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"syscall"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/persistent"
)

var errRemote = errors.New("check the original Codex chat and worktree")

// Identify сначала проверяет уже записанную связь. Путь из запроса не используется.
func (s *Service) Identify(ctx context.Context, id, thread string) (persistent.Binding, error) {
	var none persistent.Binding
	session, e := s.opts.Store.SessionForThread(ctx, thread)
	if e != nil || id != "" && id != session {
		return none, errRemote
	}
	id = session
	l, ok, e := s.opts.Store.ClaudeLink(ctx, id)
	if e != nil || !ok || thread == "" || l.ClaudeID != thread || l.Synced == 0 {
		return none, errRemote
	}
	x, e := s.opts.Store.Session(ctx, id)
	if e != nil || x.Model != l.Model {
		return none, errRemote
	}
	cfg, e := s.opts.Config(x.Repo)
	if e != nil || !isCodex(cfg.Profiles[x.Model]) {
		return none, errRemote
	}
	msgs, e := s.opts.Store.Messages(ctx, id)
	if e != nil || revertedSince(msgs, l) {
		return none, errRemote
	}
	t, e := s.opts.Store.Tree(ctx, id)
	if e != nil {
		return none, errRemote
	}
	actual, e := s.execution(ctx, id, 0, 0)
	if e != nil {
		return none, errRemote
	}
	st, e := os.Stat(actual.Repo)
	if e != nil || !st.IsDir() {
		return none, errRemote
	}
	info, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return none, errRemote
	}
	gen := mustJSON([]any{x.Repo, actual.Repo, t.GitDir, t.Version, t.OldMessage, t.OldRun, info.Dev, info.Ino})
	return persistent.Binding{Session: id, Thread: thread, Generation: fmt.Sprintf("%x", sha256.Sum256(gen))}, nil
}

// Invoke ведёт один вызов как ход без отправки модели. Захват диалога, история,
// снимки, карточки и очередь остаются общими с обычным ходом.
func (s *Service) Invoke(ctx context.Context, b persistent.Binding, c mcpserve.Call) (out mcpserve.Result, err error) {
	dispatched := false
	recorded := false
	defer func() {
		if err != nil && !dispatched {
			err = errors.Join(persistent.ErrRejected, err)
		}
	}()
	d, e := s.lock(ctx, b.Session)
	if e != nil {
		return out, errRemote
	}
	defer d.mu.Unlock()
	if d.busy() || d.follow.Enabled() || len(d.queue) > 0 {
		return out, persistent.ErrBusy
	}
	cur, e := s.Identify(ctx, d.id, b.Thread)
	if e != nil || cur != b {
		return out, errRemote
	}
	m, e := s.model(ctx, d.id)
	if e != nil || !isCodex(m.profile) {
		return out, errRemote
	}
	r := &turnRun{remote: true, s: s, d: d, ctx: ctx, model: m}
	if e = r.prepareTools(); e != nil {
		return out, e
	}
	available := slices.DeleteFunc(r.claudeTools(), func(t mcpserve.Tool) bool {
		switch t.Name {
		case "read_file", "glob", "grep", "terminal", "web_fetch", "ask_user", "invoke_skill", "explore", "swarm_status", "stop_swarm":
			return false
		case "write_file", "edit_file", "start_swarm", "run_stage":
			return m.mode != ModeBuild
		default:
			return true
		}
	})
	if c.Name == "" {
		return mcpserve.Result{Content: string(mustJSON(available))}, nil
	}
	if c.ToolUseID == "" || !slices.ContainsFunc(available, func(t mcpserve.Tool) bool { return t.Name == c.Name }) {
		return out, errRemote
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(c.Input, &args) != nil || args == nil {
		return out, errRemote
	}
	if c.Name == "swarm_status" {
		var a struct {
			Run int64 `json:"run_id"`
		}
		if json.Unmarshal(c.Input, &a) != nil {
			return out, errRemote
		}
		if a.Run != 0 {
			if _, e = s.opts.Store.GetRun(ctx, d.id, a.Run); e != nil {
				return out, errRemote
			}
		}
	}
	link, ok, e := s.opts.Store.ClaudeLink(ctx, d.id)
	if e != nil || !ok || link.ClaudeID != b.Thread {
		return out, errRemote
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return out, ErrClosed
	}
	s.wg.Add(1)
	defer s.wg.Done()
	if s.copies[m.repo] == nil {
		s.copies[m.repo] = make(chan struct{}, 1)
	}
	r.copy = s.copies[m.repo]
	s.mu.Unlock()
	run, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stop := context.AfterFunc(s.base, func() { cancel(ErrClosed) })
	defer stop()
	if e = s.opts.Store.SealReverts(run, d.id); e != nil {
		return out, e
	}
	turn, e := s.opts.Store.StartTurnFollow(run, d.id, m.name, false, m.profile.Family, nil)
	if e != nil {
		return out, e
	}
	r.ctx, r.turn = run, turn.Number
	d.turn, d.run, d.cancel, d.done = turn.Number, r, cancel, make(chan struct{})
	d.main = AgentState{Role: RoleOrchestrator, Turn: d.turn, State: AgentRunning, Title: "Codex Remote", StartedAt: turn.StartedAt}
	s.emit(d, Event{Kind: EventTurn, Turn: &turn})
	defer func() {
		state, reason := history.TurnDone, ""
		if run.Err() != nil && (!recorded || out.IsError) {
			state, reason = history.TurnStopped, "remote call interrupted"
			err = errors.Join(err, run.Err())
		} else if err != nil {
			state, reason = history.TurnFailed, "remote call failed"
		}
		d.cancel, d.wait, d.partial = nil, nil, nil
		err = errors.Join(err, s.finish(d, state, reason))
		close(d.done)
		if len(d.queue) > 0 && state == history.TurnDone && !d.hold {
			d.mu.Unlock()
			s.sendQueue(d)
			d.mu.Lock()
		}
	}()
	if _, e = s.append(d, history.Message{Role: "user", Content: textContent("Codex Remote tool request")}); e != nil {
		return out, e
	}
	content := mustJSON([]any{map[string]any{"type": "tool_use", "id": c.ToolUseID, "name": c.Name, "input": c.Input}})
	msg, e := s.append(d, history.Message{Role: "assistant", Model: m.name, Content: content})
	if e != nil {
		return out, e
	}
	cl := &claudeRun{program: "codex", link: link, started: true, recorded: map[string]int64{c.ToolUseID: msg.ID}, answered: map[string]bool{}, stop: cancel}
	cl.cond = sync.NewCond(&cl.mu)
	r.cl = cl
	d.mu.Unlock()
	if run.Err() == nil {
		dispatched = true
		out = r.mcpCall(run, c)
	}
	r.flushJournalErrs()
	d.mu.Lock()
	recorded = cl.err == nil && cl.link.Synced > msg.ID
	if !recorded && run.Err() != nil && cl.err == nil {
		_, err = s.append(d, history.Message{Role: "user", Content: resultContent(c.ToolUseID, interruptedText, true)})
	}
	return out, errors.Join(err, cl.err)
}
