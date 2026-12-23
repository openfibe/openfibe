package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/review"
)

type SpecSelection struct {
	RunID                  int64
	Change, Branch, Method string
	Authors, Extra         []string
}

func (s *Service) SpecStatus(ctx context.Context, id string) (history.SpecReview, error) {
	return s.opts.Store.CurrentSpec(ctx, id)
}

func (s *Service) specPair(ctx context.Context, r history.SpecReview) ([]config.Profile, int, error) {
	app, err := s.app()
	if err != nil {
		return nil, 0, err
	}
	if app.SpecReview == nil || len(app.SpecReview.Reviewers) != 2 {
		return nil, 0, errors.New("configure two spec_review profiles in app.yaml")
	}
	x, err := s.execution(ctx, r.Session, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	if x.Mode == ModePlan {
		return nil, 0, errors.New("switch to Build to implement a change")
	}
	cfg, err := s.opts.Config(x.Repo)
	if err != nil {
		return nil, 0, err
	}
	if len(r.Authors) == 0 {
		return nil, 0, errors.New("identify all spec author families or enter human for your own plan")
	}
	var authors []history.TaskAuthor
	for _, name := range r.Authors {
		authors = append(authors, history.TaskAuthor{Source: "plan", Family: name})
	}
	pair, err := s.reviewers(ctx, cfg, config.Stage{Review: app.SpecReview}, authors)
	if err != nil {
		return nil, 0, err
	}
	for _, p := range pair {
		if p.Kind != config.KindAPI {
			return nil, 0, fmt.Errorf("choose an API profile for isolated review instead of %s", p.Name)
		}
	}
	return pair, app.SpecReview.CallLimit(), nil
}

func (s *Service) prepareSpec(ctx context.Context, r history.SpecReview, index int) (history.SpecAttempt, []config.Profile, string, StageInputs, error) {
	a, packet, inputs, err := s.specSnapshot(ctx, r)
	if err != nil {
		return a, nil, "", inputs, err
	}
	pair, limit, err := s.specPair(ctx, r)
	if err != nil {
		return a, nil, "", inputs, err
	}
	if limit != r.Limit {
		return a, nil, "", inputs, errors.New("spec review limit changed, refresh")
	}
	for _, p := range pair {
		window := p.ContextWindow
		if window == 0 {
			window = 128000
		}
		if a.Bytes+4096 > window {
			return a, nil, "", inputs, fmt.Errorf("review packet exceeds context for %s, refine the selection", p.Name)
		}
		a.Calls = append(a.Calls, history.SpecCall{Profile: p.Name, Model: p.Model, Family: p.Family, Provider: string(p.Kind), Address: p.BaseURL})
	}
	a.Recipients = specHash(pair)
	key := a
	key.Runs = nil
	a.Snapshot = specHash([]any{r.Session, r.Change, r.Branch, index, key, packet})
	return a, pair, packet, inputs, nil
}

func (s *Service) PreviewSpec(ctx context.Context, id string, in SpecSelection) (history.SpecReview, error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return history.SpecReview{}, err
	}
	defer d.mu.Unlock()
	return s.previewLocked(ctx, d, in)
}

// previewLocked готовит снимок без отправки. Блокировка диалога уже взята.
func (s *Service) previewLocked(ctx context.Context, d *dialog, in SpecSelection) (history.SpecReview, error) {
	id := d.id
	if d.busy() || d.gateCancel != nil || d.follow.State == "active" {
		return history.SpecReview{}, ErrBusy
	}
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return r, err
	}
	if !specArtifact(in.Change, taskFile(in.Change)) {
		return r, errors.New("choose an active change")
	}
	if d.follow.Enabled() && d.follow.Change != in.Change {
		return r, errors.New("turn off carry to end first")
	}
	return s.preparePreview(ctx, r, in, d.follow.Enabled(), false)
}

func (s *Service) preparePreview(ctx context.Context, r history.SpecReview, in SpecSelection, following, automatic bool) (history.SpecReview, error) {
	id := r.Session
	if in.Method == "" {
		in.Method = "direct"
	}
	if in.Method != "direct" && in.Method != "swarm" && !(in.Method == "follow" && (r.Pending != nil || following)) {
		return r, errors.New("choose a review target")
	}
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return r, err
	}
	if x.Mode == ModePlan {
		return r, errors.New("switch to Build first")
	}
	tree, err := s.opts.Store.Tree(ctx, id)
	if err != nil {
		return r, err
	}
	if in.Branch == "" {
		in.Branch, err = reviewBranch(ctx, x.Repo, tree)
		if err != nil {
			return r, err
		}
	}
	configure := func(v *history.SpecReview) error {
		if v.State == "checking" {
			return ErrBusy
		}
		v.State, v.Reason = "select", "prepare the spec review"
		v.Method, v.Extra, v.Branch = in.Method, in.Extra, in.Branch
		v.TargetRun = in.RunID
		if in.RunID != 0 {
			v.Method = "patch"
		}
		if r.Pending != nil && r.Pending.Change != in.Change {
			return errors.New("select the pending change")
		}
		if v.Pending != nil || following {
			v.Method = "follow"
			v.TargetRun = 0
		}
		if slices.Contains(v.Authors, "") {
			if len(in.Authors) == 0 || len(in.Authors) == 1 && (in.Authors[0] == "" || in.Authors[0] == "human") {
				return errors.New("identify the missing model family for plan edits")
			}
			v.Authors = slices.DeleteFunc(v.Authors, func(name string) bool { return name == "" })
		}
		for _, name := range in.Authors {
			name = strings.TrimSpace(name)
			if name != "" && !slices.Contains(v.Authors, name) {
				v.Authors = append(v.Authors, name)
			}
		}
		return nil
	}
	if automatic {
		// Пока снимок не готов, ревизия для отмены остаётся прежней.
		err = configure(&r)
	} else {
		r, err = s.opts.Store.UpdateSpec(ctx, id, in.Change, r.Revision, configure)
	}
	if err != nil {
		return r, err
	}
	_, limit, err := s.specPair(ctx, r)
	if err != nil {
		return r, err
	}
	r.Limit = limit
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return r, err
	}
	defer release()
	a, _, _, _, err := s.prepareSpec(ctx, r, len(r.Attempts))
	if err != nil {
		return r, err
	}
	return s.opts.Store.UpdateSpec(ctx, id, r.Change, r.Revision, func(v *history.SpecReview) error {
		if automatic {
			v.Method, v.Branch, v.TargetRun = r.Method, r.Branch, r.TargetRun
		}
		v.Limit = limit
		v.Attempts = append(v.Attempts, a)
		v.State, v.Reason = "consent", "confirm external transmission to both reviewers"
		return nil
	})
}

func (s *Service) CancelSpec(ctx context.Context, id string, revision int64) error {
	r, err := s.SpecStatus(ctx, id)
	if err != nil {
		return err
	}
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	defer d.mu.Unlock()
	if !d.reviewing && (d.busy() || len(d.queue) > 0) || d.follow.Enabled() {
		return errors.New("stop active work and disable carry to end before cancelling implementation")
	}
	_, err = s.opts.Store.UpdateSpec(ctx, id, r.Change, revision, func(v *history.SpecReview) error {
		v.Interrupt("cancelled", "implementation cancelled")
		v.Pending = nil
		return nil
	})
	if err == nil && d.reviewing && d.cancel != nil {
		d.hold = true
		d.cancel(errStopped)
	}
	return err
}

func (s *Service) ReviewSpec(ctx context.Context, id, snapshot string) (err error) {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	return s.reviewLocked(ctx, d, snapshot, "")
}

// reviewLocked принимает блокировку диалога и освобождает её на всех путях.
func (s *Service) reviewLocked(ctx context.Context, d *dialog, snapshot, change string) (err error) {
	id := d.id
	if d.busy() {
		d.mu.Unlock()
		return ErrBusy
	}
	r, err := s.SpecStatus(ctx, id)
	automatic := change != ""
	if automatic && (err != nil || r.State != "select" || r.Change != change || r.Reason != pendingPreview || d.gateCancel != nil || d.follow.Enabled()) {
		d.mu.Unlock()
		return err
	}
	if !automatic && (err != nil || r.State != "consent" || r.Latest() == nil || snapshot != r.Latest().Snapshot) {
		d.mu.Unlock()
		return errors.Join(err, errors.New("confirm the current review preview"))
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
	ctx, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(s.base, func() { cancel(ErrClosed) })
	d.reviewing, d.done, d.cancel = true, make(chan struct{}), cancel
	d.mu.Unlock()
	defer func() {
		defer stop()
		defer cancel(nil)
		d.mu.Lock()
		d.reviewing, d.cancel = false, nil
		close(d.done)
		s.emitUsage(d)
		s.emit(d, Event{Kind: EventTask})
		pending := r.Pending
		if ctx.Err() != nil {
			d.hold = true
		}
		next := !d.hold && len(d.queue) > 0 && s.base.Err() == nil
		d.mu.Unlock()
		if err == nil && r.State == "approved" && pending != nil && ctx.Err() == nil {
			err = s.enableReviewed(ctx, id, r.Change, pending.Limit, pending.Profile, pending.Selected, true)
		}
		if next && (pending == nil || err == nil && r.State == "approved" && ctx.Err() == nil) {
			s.sendQueue(d)
		}
	}()
	if automatic {
		limit, stopPreview := context.WithTimeout(ctx, 30*time.Second)
		prepared, prepareErr := s.preparePreview(limit, r, SpecSelection{Change: change, Method: r.Method, Extra: r.Extra}, false, true)
		stopPreview()
		if prepareErr != nil {
			return fmt.Errorf("prepare spec review: %w", prepareErr)
		}
		r = prepared
		snapshot = r.Latest().Snapshot
		d.mu.Lock()
		s.emit(d, Event{Kind: EventTask})
		d.mu.Unlock()
	}
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return err
	}
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return err
	}
	defer release()
	update := func(fn func(*history.SpecReview) error) error {
		next, e := s.opts.Store.UpdateSpec(context.WithoutCancel(ctx), id, r.Change, r.Revision, fn)
		if e == nil {
			r = next
		}
		return e
	}
	defer func() {
		if err != nil && (r.State == "checking" || r.State == "consent") {
			err = errors.Join(err, update(func(v *history.SpecReview) error { v.Interrupt("stale", err.Error()); return nil }))
		}
	}()
	exec := s.opts.Reviewer
	if exec == nil {
		exec = native.New(native.Options{Keys: s.opts.Keys, RetryDelays: []time.Duration{}, MaxTurns: 1})
	}
	for i := 0; i <= 2; i++ {
		a, pair, packet, inputs, e := s.prepareSpec(ctx, r, len(r.Attempts)-1)
		if e != nil {
			return e
		}
		if a.Snapshot != snapshot {
			return errors.New("spec review inputs changed, request a fresh preview")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if i == 0 {
			if err = update(func(v *history.SpecReview) error { return v.ReservePair(snapshot) }); err != nil {
				return err
			}
		}
		if i == 2 {
			return update(func(v *history.SpecReview) error { return decideSpec(v, inputs) })
		}
		if err = update(func(v *history.SpecReview) error { return v.StartCall(snapshot, i) }); err != nil {
			return err
		}
		out := review.RunSpec(ctx, exec, review.SpecInput{Profile: pair[i], AuthorFamilies: r.Authors, Snapshot: snapshot, Packet: packet, Owner: fmt.Sprintf("spec-%s-%d", snapshot, i), Usage: s.journal(id).ledger})
		record := func(v *history.SpecReview) error {
			c := &v.Latest().Calls[i]
			c.State, c.Reason, c.Verdict = out.State, out.Reason, out.Report.Verdict
			c.InputTokens, c.OutputTokens = out.InputTokens, out.OutputTokens
			c.Findings = mustJSON(out.Report.Findings)
			return nil
		}
		if err = update(record); err != nil {
			latest, e := s.SpecStatus(context.WithoutCancel(ctx), id)
			if e == nil && latest.State == "cancelled" && latest.Latest() != nil && latest.Latest().Snapshot == snapshot {
				r = latest
				e = update(record)
				return errors.Join(context.Canceled, e)
			}
			return errors.Join(err, e)
		}
	}
	return nil
}

func decideSpec(r *history.SpecReview, inputs StageInputs) error {
	a := r.Latest()
	r.State, r.Reason = "approved", "two approvals for this snapshot"
	var objections []history.SpecCall
	paths := map[string]string{}
	for _, c := range a.Calls {
		if c.State == "passed" && c.Verdict == "approve" {
			continue
		}
		r.State, r.Reason = "incomplete", "both reviewers must approve"
		if c.Verdict != "" && c.Verdict != "incomplete" {
			objections = append(objections, c)
			var findings []review.Finding
			if err := json.Unmarshal(c.Findings, &findings); err != nil {
				return fmt.Errorf("decode spec findings: %w", err)
			}
			for _, f := range findings {
				if f.Severity != "Minor" && !protectedStepPath(f.File) && !strings.HasPrefix(f.File, "openspec/changes/") {
					paths[f.File] = specHash(inputs.files[f.File])
				}
			}
		}
	}
	if len(objections) > 0 {
		r.Objections, r.RejectedPlan, r.RejectedFiles = objections, a.Plan, paths
		r.State, r.Reason = "fix", "resolve findings and request both reviews again"
	} else if r.State == "approved" {
		// Замечания остаются в точном пакете до старта.
		r.RejectedFiles = nil
		r.RejectedPlan = ""
	}
	return nil
}
