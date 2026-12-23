package chat

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Один вход для окончания хода, решения по карточке, итога роя и гейта.
// Подготовка модели может ждать сеть. На это время Stop и Send остаются доступны.
func (s *Service) advance(d *dialog) error {
	if d.preparingFollow {
		return nil
	}
	for {
		refresh := false
		err := s.advanceOnce(d, &refresh)
		if !refresh {
			return err
		}
	}
}

func (s *Service) advanceOnce(d *dialog, refresh *bool) error {
	f := d.follow
	failed := f.State == "paused" && f.Code == "run_failed" && f.Notice != ""
	if (!failed && f.State != "active") || d.busy() || d.hold || d.deleted || d.gateCancel != nil || len(d.queue) > 0 || s.base.Err() != nil {
		return nil
	}
	ctx := s.base
	fail := func(code string, e error) error { return errors.Join(e, s.pauseFollow(d, code, e.Error())) }
	runs, err := s.opts.Store.Runs(ctx, d.id)
	if err != nil {
		return fail("turn_failed", err)
	}
	var current history.Run
	for _, v := range runs {
		if v.ID == f.RunID {
			current = v
		}
		if !failed && unfinished(v) {
			f.Waiting = fmt.Sprintf("waiting for swarm run %d", v.ID)
			if v.State == history.RunProposed {
				f.Waiting = fmt.Sprintf("waiting for your decision on run %d", v.ID)
			}
			return s.saveFollow(d, f)
		}
	}
	if f.ArchiveDir != "" {
		if err := cleanArchiveTemp(d.id, f.ArchiveDir); err != nil {
			return fail("finalization_blocked", err)
		}
		f.ArchiveDir = ""
	}
	if f.Archive != nil {
		return s.finishArchive(ctx, d, f)
	}
	t, l, err := s.followBase(ctx, d)
	if err != nil {
		return fail("tasks_changed", err)
	}
	reviewed, e := s.SpecStatus(ctx, d.id)
	if e != nil {
		return fail("tasks_changed", e)
	}
	if reviewed.Change != f.Change || reviewed.State == "" || reviewed.State == "cancelled" {
		return s.pauseFollow(d, "tasks_changed", "request review of this change before resuming")
	}
	if e = s.specGuard(ctx, d.id, "follow", true); e != nil {
		return s.pauseFollow(d, "tasks_changed", e.Error())
	}
	head, dirty, err := projectBase(ctx, t.Root)
	if err != nil {
		return fail("turn_failed", err)
	}
	files, ignored := splitStepPaths(dirty)
	f.Head, f.Closed, f.Total, f.Ignored, f.Waiting = head, len(l.Checked), l.total(), ignored, ""
	var final string
	if !failed && f.Recovery == nil && len(l.Open) == 0 {
		if f.Phase == "" {
			f.Idle = 0
		}
		f.Phase = "checks"
		if len(dirty) > 0 {
			return s.saveFollow(d, pausedFollow(f, "finalization_blocked", "resolve uncommitted files: "+strings.Join(dirty, ", ")))
		}
		final, err = s.finalStage(ctx, t, &f)
		if err != nil {
			code := "finalization_blocked"
			if errors.Is(err, errFinalIdle) {
				code = "no_progress"
			}
			return s.saveFollow(d, pausedFollow(f, code, err.Error()))
		}
		if f.Phase == "archive" {
			return s.beginArchive(d, t, f)
		}
	} else if len(l.Open) > 0 {
		f.Phase, f.Progress, f.FinalStage = "", "", ""
	}
	if !failed && f.Recovery == nil && f.Idle >= 2 {
		return s.pauseFollow(d, "no_progress", "two consecutive turns without progress")
	}
	message := fmt.Sprintf("Follow-through: %s, %d open tasks.\n%s\nUncommitted files: %v. %s", f.Change, len(l.Open), strings.Join(l.Open[:min(5, len(l.Open))], "\n"), files, f.Notice)
	if final != "" {
		message = "Follow-through: finalize " + f.Change + ". " + final
	}
	if failed {
		message = "Carry to end paused. Report the following failure once."
		if current.Noted {
			message += " " + f.Notice
		}
	}
	if winner(current) && !current.Applied && !containsChecked(l, f.Item) {
		message += fmt.Sprintf("\nUse apply_swarm with run_id %d for %s.", current.ID, f.Item)
	}
	override := ""
	if f.Recovery != nil {
		var wait bool
		message, wait, err = s.prepareRecovery(ctx, d, &f, t, l, files)
		if err != nil {
			return fail("recovery_blocked", err)
		}
		if wait {
			return nil
		}
		if f.Recovery == nil {
			if err = s.saveFollow(d, f); err != nil {
				return err
			}
			*refresh = true
			return nil
		}
		if f.Idle >= 2 {
			return s.pauseFollow(d, "no_progress", strings.TrimSpace("two recovery turns without progress on "+f.Item+" "+f.Reason))
		}
		override = f.Profile
	}
	seq := d.seq
	d.preparingFollow = true
	d.mu.Unlock()
	var model turnModel
	if override != "" {
		model, err = s.recoveryModel(ctx, d.id, f)
	} else {
		model, err = s.model(ctx, d.id)
	}
	d.mu.Lock()
	d.preparingFollow = false
	if d.deleted || d.hold || d.busy() || ctx.Err() != nil {
		return nil
	}
	if seq != d.seq {
		*refresh = true
		return nil
	}

	if err != nil {
		if override != "" {
			return fail("recovery_blocked", fmt.Errorf("load %s: %w", override, err))
		}
		return fail("turn_failed", err)
	}
	if override != "" {
		if model.task != f.Task || model.profile.Lane != config.LanePaid {
			return fail("recovery_blocked", errors.New("check task, policy and paid recovery profile"))
		}
		guard := newRecoveryGuard(t, f)
		if err = s.verifyRecovery(ctx, d.id, guard); err != nil {
			return fail("recovery_blocked", err)
		}
		model.recoveryGuard = guard
	}
	if model.profile.Lane == config.LanePaid && f.Spent+f.Reserved >= f.Limit {
		if failed {
			f.Notice = ""
			return s.saveFollow(d, f)
		}
		return s.saveFollow(d, pausedFollow(f, "budget", budgetReason(f)))
	}
	model.automatic, model.recovering = true, override != ""
	if err = s.saveFollow(d, f); err != nil {
		return err
	}
	if err = s.start(d, model, []history.Message{{Role: "user", Content: textContent(message)}}); err != nil {
		return fail("turn_failed", err)
	}
	return nil
}

func (s *Service) wakeFollow(d *dialog) {
	if err := s.advance(d); err != nil {
		s.emit(d, Event{Kind: EventNotice, Notice: err.Error()})
	}
}

func (s *Service) afterFollowTurn(d *dialog, t history.Turn) error {
	f := d.follow
	if f.State != "active" {
		return nil
	}
	if t.State == history.TurnFailed || t.State == history.TurnStopped {
		code := "turn_failed"
		if t.State == history.TurnStopped {
			code = "stopped"
		} else if f.Recovery != nil && d.autoTurn == t.Number {
			code = "recovery_blocked"
		}
		reason := t.Reason
		if code == "recovery_blocked" {
			reason = f.Profile + ": " + reason
		}
		return s.pauseFollow(d, code, reason)
	}
	if f.Recovery != nil && f.Recovery.Delivered && d.autoTurn != t.Number {
		tree, _, err := s.followBase(context.Background(), d)
		if err != nil {
			return s.pauseFollow(d, "tasks_changed", err.Error())
		}
		return s.recoveryProgress(d, tree)
	}
	if t.Number != d.autoTurn {
		return nil
	}
	tree, l, err := s.followBase(context.Background(), d)
	if err != nil {
		return s.pauseFollow(d, "tasks_changed", err.Error())
	}
	if f.Recovery != nil {
		if d.run == nil || !d.run.model.recovering {
			return nil
		}
		if err = s.verifyRecovery(context.Background(), d.id, d.run.model.recoveryGuard); err != nil {
			return s.pauseFollow(d, "recovery_blocked", err.Error())
		}
		return s.recoveryProgress(d, tree)
	}
	head, _, err := projectBase(context.Background(), tree.Root)
	if err != nil {
		return s.pauseFollow(d, "turn_failed", err.Error())
	}
	if f.Head == head && len(l.Checked) <= f.Closed && d.autoRun == f.RunID {
		f.Idle++
	} else {
		f.Idle = 0
	}
	f.Head, f.Closed, f.Total = head, len(l.Checked), l.total()
	return s.saveFollow(d, f)
}

func settleRun(f *history.Follow, id int64, paid int) {
	f.SetReservation(id, 0)
	if f.Selected == id {
		return
	}
	f.Charges = maps.Clone(f.Charges)
	if f.Charges == nil {
		f.Charges = make(map[int64]int)
	}
	f.Spent += max(0, paid-f.Charges[id])
	f.Charges[id] = max(paid, f.Charges[id])
}

// Повтор судьи принадлежит исходному прогону даже после смены пункта.
// Резерв и постановка в очередь фиксируются одной транзакцией.
func reserveJudge(d *dialog, r history.Run) (*history.Follow, error) {
	f := d.follow
	limit, err := judgeLimit(r)
	if err != nil {
		return nil, err
	}
	if limit.Paid != f.Charges[r.ID] {
		return nil, fmt.Errorf("check paid call count of run %d", r.ID)
	}
	f.SetReservation(r.ID, limit.Reserved)
	if f.Reserved > f.Limit-f.Spent {
		return nil, errors.New(budgetReason(d.follow))
	}
	return &f, nil
}

// Только переход, повторная запись Noted никогда не перезапускает доработку.
func (s *Service) followTransition(ctx context.Context, d *dialog, r history.Run) (*history.Follow, error) {
	f := d.follow
	_, owned := f.Charges[r.ID]
	if !f.Enabled() || r.ID != f.RunID && !owned {
		return nil, nil
	}
	if owned && r.State == history.RunQueued && r.TaskID != "" {
		return reserveJudge(d, r)
	}
	if !ended(r.State) && !trialFailedRun(r) && r.State != history.RunRejected {
		return nil, nil
	}
	old, err := s.opts.Store.GetRun(ctx, d.id, r.ID)
	if err != nil {
		return nil, err
	}
	if old.State == r.State && trialFailedRun(old) == trialFailedRun(r) {
		return nil, nil
	}
	settleRun(&f, r.ID, r.PaidCalls)
	if r.ID != f.RunID {
		return &f, nil
	}
	f.Waiting = ""
	if r.State == history.RunRejected {
		if !r.Noted {
			f.Notice = fmt.Sprintf("The user declined run %d: %s", r.ID, r.Error)
		}
		return &f, nil
	}
	if errors.Is(context.Cause(s.base), ErrClosed) || f.Code == "stopped" || f.Code == "reverted" {
		return &f, nil
	}
	_, _, err = s.followBase(ctx, d)
	if err != nil {
		f = pausedFollow(f, "tasks_changed", err.Error())
		return &f, nil
	}
	if r.State == history.RunFinished && !r.ExecutionError && r.Status == string(run.StatusNeedsHuman) {
		f.Recovery = &history.Recovery{RunID: r.ID, Item: f.Item, Base: r.Base, Profile: f.Profile}
		f.Idle = 0
	} else if !winner(r) && f.State == "active" {
		why := fmt.Sprintf("swarm run %d %s %s: %s", r.ID, r.State, r.Status, r.Error)
		if trialFailedRun(r) {
			why = trialText(r)
		}
		f = pausedFollow(f, "run_failed", why)
		f.Notice = why
	}
	return &f, nil
}

func (s *Service) startFollowTurn(d *dialog, m turnModel) (history.Turn, error) {
	f := d.follow
	paid := m.profile.Lane == config.LanePaid
	var update *history.Follow
	if f.Enabled() {
		if paid {
			f.Spent++
		}
		if m.recovering {
			rec := *f.Recovery
			rec.Calls++
			f.Recovery = &rec
		}
		update = &f
	}
	t, err := s.opts.Store.StartTurnFollow(context.Background(), d.id, m.name, paid, m.profile.Family, update)
	if err == nil && update != nil {
		if m.automatic {
			d.autoTurn, d.autoRun = t.Number, f.RunID
		}
		s.publishFollow(d, f)
	}
	return t, err
}

func (s *Service) queueNote(ctx context.Context, id, text string) bool {
	d, err := s.lock(ctx, id)
	if err != nil {
		return true
	}
	defer d.mu.Unlock()
	f := d.follow
	if !f.Enabled() {
		return false
	}
	d.notes = append(slices.Clone(d.notes), text)
	if f.State != "active" || d.busy() || len(d.queue) > 0 || d.hold || f.Recovery != nil {
		return true
	}
	m, err := s.model(ctx, id)
	if err != nil {
		if e := s.pauseFollow(d, "turn_failed", err.Error()); e != nil {
			s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
		}
		return true
	}
	if m.profile.Lane == config.LanePaid && f.Spent+f.Reserved >= f.Limit {
		return true
	}
	if err = s.start(d, m, nil); err != nil {
		err = errors.Join(err, s.pauseFollow(d, "turn_failed", err.Error()))
		s.emit(d, Event{Kind: EventNotice, Notice: err.Error()})
	}
	return true
}
