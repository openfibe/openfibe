package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/snapshot"
)

func followSpecs() []tools.Spec {
	return []tools.Spec{
		{Name: applyTool, Description: "Apply the latest judged swarm winner for the current task in this chat copy without committing.", InputSchema: json.RawMessage(`{"type":"object","properties":{"run_id":{"type":"integer"}},"required":["run_id"],"additionalProperties":false}`)},
		{Name: "commit_step", Description: "Commit only the listed changed files to the chat branch. Use literal relative file paths, including tasks.md.", InputSchema: json.RawMessage(`{"type":"object","properties":{"message":{"type":"string"},"paths":{"type":"array","items":{"type":"string"}}},"required":["message","paths"],"additionalProperties":false}`)},
	}
}

func followError(err error) tools.Result { return tools.Result{IsError: true, Content: err.Error()} }

func (r *turnRun) followTool(ctx context.Context, c toolCall) tools.Result {
	if !r.model.follow || r.model.mode != ModeBuild {
		return followError(errors.New("carry to end is unavailable"))
	}
	var in struct {
		RunID   int64 `json:"run_id"`
		Message string
		Paths   []string
	}
	if err := json.Unmarshal(c.Input, &in); err != nil {
		return followError(err)
	}
	if err := r.lockCopy(ctx); err != nil {
		return followError(err)
	}
	defer r.unlockCopy()
	if err := r.s.specGuard(ctx, r.d.id, "follow", true); err != nil {
		return followError(err)
	}
	d, s := r.d, r.s
	d.mu.Lock()
	defer d.mu.Unlock()
	f := d.follow
	if f.State != "active" {
		return followError(errors.New("carry to end is not active"))
	}
	t, err := s.opts.Store.Tree(ctx, d.id)
	if err != nil {
		return followError(err)
	}
	if t.GitDir != f.GitDir || t.Root != r.model.repo || t.Branch != "fibe/session-"+d.id {
		return followError(errors.New("invalid chat branch"))
	}
	if _, err = gitx.VerifyPersistent(ctx, t.Root, expected(t)); err != nil {
		return followError(errors.Join(err, s.pauseFollow(d, "wrong_branch", err.Error())))
	}
	if c.Name == "commit_step" {
		if f.Recovery != nil && (!f.Recovery.Delivered || r.model.recoveryGuard == nil) {
			return followError(errors.New("wait for a guarded recovery turn before committing"))
		}
		for _, p := range in.Paths {
			if protectedStepPath(p) {
				return followError(fmt.Errorf("cannot commit %q", p))
			}
		}
		if err = s.followScope(ctx, d.id, in.Paths); err != nil {
			return followError(errors.Join(err, s.pauseFollow(d, "recovery_blocked", err.Error())))
		}
		if f.RunID != 0 {
			run, e := s.opts.Store.GetRun(ctx, d.id, f.RunID)
			if e != nil {
				return followError(e)
			}
			if unfinished(run) {
				return followError(fmt.Errorf("wait for swarm run %d", run.ID))
			}
		}
		if guard := r.model.recoveryGuard; guard != nil {
			if err = s.verifyRecovery(ctx, d.id, guard); err != nil {
				return followError(errors.Join(err, s.pauseFollow(d, "recovery_blocked", err.Error())))
			}
		}
		sha, e := gitx.CommitStep(ctx, t.Root, t.Branch, in.Message, in.Paths)
		if errors.Is(e, gitx.ErrWrongBranch) {
			e = errors.Join(e, s.pauseFollow(d, "wrong_branch", e.Error()))
		}
		if e != nil {
			return followError(e)
		}
		if g := r.model.recoveryGuard; g != nil {
			if err = r.saveRecoveryCheckpoint(sha, g.before.Hash); err != nil {
				return followError(errors.Join(err, s.pauseFollow(d, "recovery_blocked", err.Error())))
			}
		}
		s.emit(d, Event{Kind: EventTask})
		return tools.Result{Content: "committed " + sha}
	}
	if in.RunID == 0 || in.RunID != f.RunID || f.Recovery != nil {
		return followError(errors.New("expected the latest winning run of this change"))
	}
	run, e := s.opts.Store.GetRun(ctx, d.id, in.RunID)
	if e != nil {
		return followError(e)
	}
	if run.Applied {
		return followError(fmt.Errorf("swarm run %d is already applied", run.ID))
	}
	if !winner(run) {
		return followError(fmt.Errorf("swarm run %d has no judged winner", run.ID))
	}
	res, diff, e := prepareWinner(ctx, history.Session{Repo: t.Root}, run)
	if errors.Is(e, ErrApplyConflict) {
		e = errors.Join(e, s.pauseFollow(d, "apply_conflict", e.Error()))
	}
	if e != nil {
		return followError(e)
	}
	// changePaths может показать уведомление под d.mu. Проверяем согласие ещё раз перед записью.
	d.mu.Unlock()
	result := r.changePaths(ctx, res.Files, func(repo *snapshot.Repo, before string) tools.Result {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.follow.State != "active" || d.follow.RunID != run.ID {
			return followError(errors.New("carry to end was paused or disabled"))
		}
		if err := s.guardSpecPatch(ctx, d.id, run, diff); err != nil {
			return followError(err)
		}
		if err := s.applyWinner(ctx, t.Root, run, res, diff, repo, before); err != nil {
			return followError(err)
		}
		s.emit(d, Event{Kind: EventTask})
		return tools.Result{Content: "applied " + strings.Join(res.Files, ", ")}
	})
	d.mu.Lock()
	return result
}

func (s *Service) bindRun(ctx context.Context, d *dialog, x history.Session, r history.Run) (history.Follow, error) {
	f := d.follow
	if !f.Enabled() {
		return f, nil
	}
	if r.Slider == config.ModeCheap {
		return f, errors.New("choose a mode with a judge")
	}
	if f.State != "active" || f.Recovery != nil {
		return f, errors.New("cannot start a swarm while paused or recovering a task")
	}
	_, l, err := s.followBase(ctx, d)
	if err != nil {
		return f, errors.Join(err, s.pauseFollow(d, "tasks_changed", err.Error()))
	}
	if f.RunID != 0 && f.RunID != r.ID {
		old, err := s.opts.Store.GetRun(ctx, d.id, f.RunID)
		if err != nil {
			return f, err
		}
		if unfinished(old) || winner(old) && !old.Applied && f.Retry != old.ID && !containsChecked(l, f.Item) {
			return f, fmt.Errorf("finish or apply swarm run %d first", old.ID)
		}
	}
	if l.first() == "" {
		return f, errors.New("no open tasks")
	}
	if files, _ := splitStepPaths(r.Dirty); len(files) > 0 {
		return f, fmt.Errorf("commit changed files first: %s", strings.Join(files, ", "))
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return f, err
	}
	m, err := cfg.Mode(r.Slider)
	if err != nil {
		return f, err
	}
	f.SetReservation(r.ID, m.MaxPaidCalls)
	if f.Limit-f.Spent < f.Reserved {
		return f, errors.Join(errors.New(budgetReason(d.follow)), s.pauseFollow(d, "budget", budgetReason(d.follow)))
	}
	a, ok, err := s.opts.Store.ActiveTask(ctx, d.id)
	if err != nil {
		return f, err
	}
	f.Task = history.TaskRef{}
	if ok {
		f.Task = history.TaskRef{TaskID: a.ID, Version: a.Policy.Version}
	}
	f.Item, f.Head, f.Idle = l.first(), r.Base, 0
	return f, nil
}

func containsChecked(l followTasks, item string) bool {
	for _, v := range l.Checked {
		if v == item {
			return true
		}
	}
	return false
}
