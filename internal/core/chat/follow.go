package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
)

type FollowOptions struct {
	Changes, Profiles []string
	Minimum           int
	Default           string
	Ready             []int64
}

func (s *Service) FollowOptions(ctx context.Context, id string) (FollowOptions, error) {
	var o FollowOptions
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return o, err
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return o, err
	}
	if t.ID == "" || s.opts.WorktreeRoot == "" {
		return o, errors.New("create a dedicated chat worktree first")
	}
	cfg, err := s.opts.Config(t.Project)
	if err != nil {
		return o, err
	}
	m, err := cfg.Mode(sliderOf(x))
	if err != nil {
		return o, err
	}
	o.Minimum = m.MaxPaidCalls + 1
	choices, err := s.Models(ctx, t.Project)
	if err != nil {
		return o, err
	}
	for _, c := range choices {
		if c.Paid && c.Unavailable == "" {
			name := c.Name
			o.Profiles = append(o.Profiles, name)
			if name == x.Model {
				o.Default = name
			}
		}
	}
	slices.Sort(o.Profiles)
	runs, err := s.opts.Store.Runs(ctx, id)
	if err != nil {
		return o, err
	}
	for _, r := range runs {
		if r.ID > t.OldRun && winner(r) && !r.Applied {
			o.Ready = append(o.Ready, r.ID)
		}
	}
	o.Changes, err = followChanges(x.Repo)
	slices.Sort(o.Changes)
	return o, err
}

func winner(r history.Run) bool {
	return r.State == history.RunFinished && r.Status == string(run.StatusReadyForReview) && !r.ExecutionError
}

func unfinished(r history.Run) bool {
	return r.State == history.RunProposed || r.State == history.RunQueued || r.State == history.RunTrying || r.State == history.RunRunning
}

func (s *Service) saveFollow(d *dialog, f history.Follow) error {
	if err := s.opts.Store.SaveFollow(context.Background(), d.id, f); err != nil {
		return err
	}
	s.publishFollow(d, f)
	return nil
}

func (s *Service) publishFollow(d *dialog, f history.Follow) {
	d.follow = f
	s.emit(d, Event{Kind: EventFollow, Follow: &f})
}

func pausedFollow(f history.Follow, code, reason string) history.Follow {
	f.State, f.Code, f.Reason, f.Waiting = "paused", code, reason, ""
	return f
}

func (s *Service) pauseFollow(d *dialog, code, reason string) error {
	if d.follow.State != "active" {
		return nil
	}
	return s.saveFollow(d, pausedFollow(d.follow, code, reason))
}

// Настройки лимитов и ключ API не входят в идентификатор получателя.
func profileKey(p config.Profile) string {
	return treeToken(string(p.Kind), string(p.Lane), p.BaseURL, p.Model, p.Program, p.Executor, p.FormatOf())
}

func (s *Service) recoveryModel(ctx context.Context, id string, f history.Follow) (turnModel, error) {
	if f.ProfileKey == "" || f.Profile == "" {
		return turnModel{}, errors.New("enable carry to end again to confirm the recovery provider")
	}
	return s.modelFor(ctx, id, f.Profile, f.ProfileKey)
}

func (s *Service) checkFollow(ctx context.Context, id string, f *history.Follow) (turnModel, error) {
	m, err := s.model(ctx, id)
	if err != nil {
		return m, err
	}
	if m.mode != ModeBuild {
		return m, errors.New("switch the chat to Build")
	}
	x, err := s.opts.Store.Session(ctx, id)
	if err != nil {
		return m, err
	}
	if sliderOf(x) == config.ModeCheap {
		return m, errors.New("switch from Cheap to Balanced or Power, a judged result is required")
	}
	if f.Profile == "" {
		return m, errors.New("select a paid recovery profile")
	}
	if f.State == "paused" && f.ProfileKey == "" {
		return m, errors.New("enable carry to end again to confirm the recovery provider")
	}
	p, err := s.modelFor(ctx, id, f.Profile, f.ProfileKey)
	if err != nil {
		return m, fmt.Errorf("check recovery profile %s: %w", f.Profile, err)
	}
	if p.profile.Lane != config.LanePaid {
		return m, errors.New("select a paid recovery profile")
	}
	f.ProfileKey = profileKey(p.profile)
	return m, nil
}

func (s *Service) EnableFollow(ctx context.Context, id, change string, limit int, profile string, selected int64) error {
	return s.enableReviewed(ctx, id, change, limit, profile, selected, false)
}

func (s *Service) enableReviewed(ctx context.Context, id, change string, limit int, profile string, selected int64, approved bool) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if d.busy() || (!approved && len(d.queue) > 0) || d.follow.Enabled() || d.gateCancel != nil {
		return ErrBusy
	}
	o, err := s.FollowOptions(ctx, id)
	if err != nil {
		return err
	}
	if limit < o.Minimum {
		return fmt.Errorf("set a paid call limit of at least %d", o.Minimum)
	}
	if profile == "" {
		profile = o.Default
	}
	f := history.Follow{Results: d.follow.Results, Change: change, Limit: limit, Profile: profile, State: "active", Selected: selected, RunID: selected}
	m, err := s.checkFollow(ctx, id, &f)
	if err != nil {
		return err
	}
	t, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return err
	}
	f.GitDir = t.GitDir
	f.Task = m.task
	runs, err := s.opts.Store.Runs(ctx, id)
	if err != nil {
		return err
	}
	for _, r := range runs {
		if unfinished(r) {
			return fmt.Errorf("finish swarm run %d first", r.ID)
		}
	}
	if selected != 0 && !slices.Contains(o.Ready, selected) {
		return fmt.Errorf("cannot apply swarm run %d", selected)
	}
	head, dirty, err := projectBase(ctx, m.repo)
	if err != nil {
		return err
	}
	if len(dirty) > 0 {
		return fmt.Errorf("commit or remove uncommitted files: %s", strings.Join(dirty, ", "))
	}
	l, err := readFollowTasks(m.repo, change)
	if err != nil {
		return err
	}
	if l.first() == "" || !slices.Contains(o.Changes, change) {
		return errors.New("select a change with open tasks")
	}
	if t.Branch != "fibe/session-"+d.id {
		return errors.New("check the chat branch before enabling carry to end")
	}
	if err = s.followScope(ctx, id, []string{taskFile(change)}); err != nil {
		return err
	}
	f.Head, f.Total, f.Closed, f.Item = head, l.total(), len(l.Checked), l.first()
	if !approved {
		return s.requestImplementation(ctx, id, change, &f, true)
	}
	v, e := s.SpecStatus(ctx, id)
	if e != nil {
		return e
	}
	if v.Change != change || v.State != "approved" || v.Pending == nil || v.Pending.Task != f.Task || v.Pending.ProfileKey != f.ProfileKey {
		return errors.New("carry request changed, review again")
	}
	if err = s.specGuard(ctx, id, "follow", false); err != nil {
		return err
	}
	if err = s.opts.Store.StartReviewedFollow(ctx, id, v.Revision, f); err != nil {
		return err
	}
	s.publishFollow(d, f)
	d.hold = false
	return s.advance(d)
}

func (s *Service) followScope(ctx context.Context, id string, paths []string) error {
	a, ok, err := s.opts.Store.ActiveTask(ctx, id)
	if err != nil {
		return err
	}
	if ok {
		if outside := outsideTask(paths, a.Policy.Paths); len(outside) > 0 {
			return fmt.Errorf("outside active task paths: %s", strings.Join(outside, ", "))
		}
	}
	return nil
}

func (s *Service) ControlFollow(ctx context.Context, id, action string, limit int) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	f := d.follow
	if !f.Enabled() {
		return errors.New("carry to end is off")
	}
	if digest, ok := strings.CutPrefix(action, "archive:"); ok {
		trusted, e := s.opts.Store.TrustedCLI(ctx)
		if e != nil {
			return e
		}
		if trusted == nil || trusted.Digest != digest || digest == "" {
			return errors.New("OpenSpec installation changed, refresh before allowing archive")
		}
		f.CLI = trusted
		action = "archive"
	}
	switch action {
	case "pause":
		return s.pauseFollow(d, "user_paused", "paused by the user")
	case "off":
		d.cancelGate()
		return s.saveFollow(d, history.Follow{Results: f.Results})
	case "limit":
		o, e := s.FollowOptions(ctx, id)
		if e != nil {
			return e
		}
		if minimum := max(o.Minimum, f.Spent+f.Reserved); limit < minimum {
			return fmt.Errorf("set a paid call limit of at least %d", minimum)
		}
		f.Limit = limit
		return s.saveFollow(d, f)
	case "archive":
		if f.Phase != "archive" || f.CLI == nil || f.State != "paused" {
			return errors.New("refresh the archive request")
		}
		d.archiveConsent = specHash([]any{f.Head, f.Task, f.CLI})
		fallthrough
	case "resume":
		if f.State != "paused" {
			return errors.New("carry to end is already active")
		}
		// Ручной ход на паузе начался без защиты доработки. Он не должен
		// получить право коммита посреди работы через Resume.
		if f.Recovery != nil && f.Recovery.Delivered && d.busy() {
			return ErrBusy
		}
		if _, err = s.checkFollow(ctx, id, &f); err != nil {
			return err
		}
		for runID := range f.Reservations {
			r, e := s.opts.Store.GetRun(ctx, id, runID)
			if e != nil {
				return e
			}
			if r.State == history.RunInterrupted {
				paid := r.PaidCalls
				if r.Usage != nil {
					paid = max(paid, r.Usage.Paid.Calls)
				}
				settleRun(&f, r.ID, paid)
			}
		}
		if f.Recovery != nil && f.Recovery.Delivered {
			t, _, e := s.followBase(ctx, d)
			if e != nil {
				return e
			}
			if e = s.refreshRecovery(ctx, d, t, &f); e != nil {
				return e
			}
		}
		if f.Code == "apply_conflict" {
			f.Retry = f.RunID
		}
		f.State, f.Code, f.Reason, f.Idle = "active", "", "", 0
		d.hold = false
		if err = s.saveFollow(d, f); err != nil {
			return err
		}
		if !d.busy() && len(d.queue) > 0 {
			d.mu.Unlock()
			err = s.begin(ctx, id, nil)
			d.mu.Lock()
			if err != nil {
				return errors.Join(err, s.pauseFollow(d, "turn_failed", err.Error()))
			}
			return nil
		}
		return s.advance(d)
	}
	return fmt.Errorf("unknown carry action %q", action)
}

func protectedStepPath(p string) bool {
	if tools.IsSecret(p) {
		return true
	}
	for _, part := range strings.Split(p, "/") {
		if tools.IsSecret(part) || tools.IsFibeName(part) || strings.EqualFold(part, ".git") || part == ".." || part == "" || part == "." {
			return true
		}
	}
	return false
}

func splitStepPaths(paths []string) (allowed, ignored []string) {
	for _, p := range paths {
		if protectedStepPath(p) {
			ignored = append(ignored, p)
		} else {
			allowed = append(allowed, p)
		}
	}
	return
}

func budgetReason(f history.Follow) string {
	return fmt.Sprintf("paid call limit: %d of %d used, %d reserved", f.Spent, f.Limit, f.Reserved)
}

func (s *Service) followBase(ctx context.Context, d *dialog) (history.Tree, followTasks, error) {
	f := d.follow
	t, err := s.opts.Store.Tree(ctx, d.id)
	if err != nil {
		return t, followTasks{}, err
	}
	if t.State != "ready" || t.GitDir != f.GitDir || t.Pending != "" || t.Branch != "fibe/session-"+d.id {
		return t, followTasks{}, errors.New("chat worktree changed")
	}
	if _, err = gitx.VerifyPersistent(ctx, t.Root, expected(t)); err != nil {
		return t, followTasks{}, err
	}
	l, err := readFollowTasks(t.Root, f.Change)
	if err != nil {
		return t, l, err
	}
	if l.total() < f.Total {
		return t, l, errors.New("tasks were removed from " + taskFile(f.Change))
	}
	if (f.RunID != 0 || f.Recovery != nil) && !slices.Contains(l.Open, f.Item) && !slices.Contains(l.Checked, f.Item) {
		return t, l, fmt.Errorf("task changed: %s", f.Item)
	}
	return t, l, nil
}

func (d *dialog) cancelGate() {
	if d.gateCancel != nil {
		d.gateCancel()
		d.gateCancel = nil
		d.gateGeneration++
	}
}
