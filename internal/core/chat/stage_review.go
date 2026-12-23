package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Запрос из пустой папки исключает remote и url.*.insteadOf из конфига проекта.
func remoteHead(ctx context.Context, url, branch string) (string, error) {
	if url == "" || branch == "" || strings.HasPrefix(url, "-") || strings.Contains(url, "::") && !strings.Contains(url, "://") || (!filepath.IsAbs(url) && !strings.Contains(url, ":")) {
		return "", errors.New("set an explicit repository address and branch")
	}
	dir, err := os.MkdirTemp("", "fibe-remote-")
	if err != nil {
		return "", fmt.Errorf("prepare remote check: %w", err)
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	env := append(gitx.WorktreeEnv(), "GIT_TERMINAL_PROMPT=0", "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir), "GIT_ALLOW_PROTOCOL=file:https:http:ssh:git")
	ref := "refs/heads/" + branch
	if _, err = gitx.Run(ctx, dir, env, nil, "check-ref-format", ref); err != nil {
		return "", errors.New("check the remote branch name")
	}
	result, err := gitx.Run(ctx, dir, env, nil, "ls-remote", "--refs", "--exit-code", "--", url, ref)
	if err != nil {
		return "", errors.New("cannot confirm push, check the remote address, branch and access")
	}
	for _, line := range strings.Split(string(result.Stdout), "\n") {
		if sha, name, ok := strings.Cut(line, "\t"); ok && name == ref {
			return sha, nil
		}
	}
	return "", errors.New("remote branch not found")
}

func (s *Service) confirmPush(ctx context.Context, t history.Task, q StageRequest) error {
	a, err := s.startStage(ctx, t, q)
	if err != nil {
		return err
	}
	sha, checkErr := remoteHead(ctx, q.RemoteURL, q.Branch)
	v := StageResult{Outcome: "push", PushSHA: sha}
	state := "passed"
	if checkErr == nil && sha != q.SHA {
		checkErr = errors.New("remote branch does not point to HEAD")
	}
	if checkErr != nil {
		state = "failed"
		v.Reason = checkErr.Error()
	}
	return errors.Join(checkErr, s.opts.Store.FinishStageAttempt(context.WithoutCancel(ctx), t.SessionID, a.ID, state, mustJSON(v)))
}

func (s *Service) runReview(ctx context.Context, d *dialog, root string, t history.Task, p TaskPolicyData, st config.Stage, checkOnly, manual bool) (tools.Result, error) {
	var out tools.Result
	ready, err := s.TaskReadiness(ctx, d.id)
	if err != nil {
		return out, err
	}
	idx := slices.IndexFunc(ready.Stages, func(v StageReadiness) bool { return v.ID == st.ID })
	if p.LocalReview && checkOnly {
		return out, errors.New("push checks are unavailable for local review")
	}
	if idx < 0 || ready.HeadSHA == "" || p.BaseSHA == "" || !p.AllowExternal || !p.LocalReview && (p.RemoteURL == "" || p.Branch == "") {
		return out, errors.New("check the task base and review target and authorize external review")
	}
	q := StageRequest{Stage: st, Base: p.BaseSHA, SHA: ready.HeadSHA, RemoteURL: p.RemoteURL, Branch: p.Branch, LocalReview: p.LocalReview, TargetVersion: p.TargetVersion}
	if checkOnly {
		return out, s.confirmPush(ctx, t, q)
	}
	v := ready.Stages[idx]
	if v.needsFix {
		return tools.Result{IsError: true, Content: "fix required findings before retrying on a new commit"}, nil
	}
	if !ready.scopeChecked {
		return out, errors.New("confirm the commit scope before external review")
	}
	if len(ready.ExtraPaths) > 0 {
		return out, errors.New("resolve out-of-scope commits before external review")
	}
	if len(p.BaseSHA) != len(q.SHA) || strings.Trim(p.BaseSHA, "0123456789abcdef") != "" {
		return out, errors.New("choose a valid task base")
	}
	if merged, err := gitx.NewRepo(root).IsMerged(ctx, p.BaseSHA, q.SHA); err != nil || !merged {
		return out, errors.New("choose a valid task base")
	}
	cfg, err := s.opts.Config(root)
	if err != nil {
		return out, err
	}
	profiles, err := s.reviewers(ctx, cfg, st, ready.Authors)
	if err != nil {
		return out, err
	}
	if len(v.MissingReviewers) > 0 && v.Limit-v.Calls < len(v.MissingReviewers) || (!manual && v.Status == Blocked) {
		return out, errors.New(v.Reason)
	}
	if !p.LocalReview {
		if err = s.confirmPush(ctx, t, q); err != nil {
			return out, err
		}
	}
	if len(v.MissingReviewers) == 0 {
		return out, nil
	}
	patch, err := gitOut(ctx, root, nil, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--relative", p.BaseSHA, q.SHA, "--", ".")
	if err != nil {
		return out, fmt.Errorf("prepare review diff: %w", err)
	}
	exec := s.opts.Reviewer
	if exec == nil {
		exec = run.DefaultExecutor(s.opts.Keys, "")
	}
	for _, prof := range profiles {
		if !slices.Contains(v.MissingReviewers, prof.Name) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if userHead(ctx, root) != q.SHA {
			return out, errors.New("commit changed, request review again")
		}
		q.Reviewer, q.Model, q.Family = prof.Name, prof.Model, prof.Family
		a, err := s.startStage(ctx, t, q)
		if err != nil {
			return out, err
		}
		s.reviewUpdated(d)
		res := review.RunRequired(ctx, exec, review.RequiredInput{Profile: prof, AuthorFamilies: authorsOf(ready.Authors), Base: p.BaseSHA, SHA: q.SHA, Patch: string(patch), Owner: reviewOwner(a.ID), Usage: s.journal(d.id).ledger})
		result := StageResult{ResponseModel: res.ResponseModel, Outcome: res.State, Reason: res.Reason, InputTokens: res.InputTokens, OutputTokens: res.OutputTokens}
		if !p.LocalReview {
			result.PushSHA = q.SHA
		}
		if res.Report.SHA != "" {
			r := StageReview{Reviewer: prof.Name, SHA: res.Report.SHA, Verdict: res.Report.Verdict, Findings: res.Report.Findings}
			for _, f := range r.Findings {
				r.Severities = append(r.Severities, f.Severity)
			}
			result.Reviews = []StageReview{r}
		}
		if err = s.opts.Store.FinishStageAttempt(context.WithoutCancel(ctx), d.id, a.ID, res.State, mustJSON(result)); err != nil {
			return out, err
		}
		s.reviewUpdated(d)
		out.Content += fmt.Sprintf("%s: %s %s %s\n", prof.Name, res.State, res.Reason, mustJSON(result.Reviews))
		out.IsError = out.IsError || res.State != "passed"
	}
	return out, nil
}

func (s *Service) reviewUpdated(d *dialog) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s.emitUsage(d)
	s.emit(d, Event{Kind: EventTask})
}

// ReviewTask — явная кнопка. Удержание d.mu на время модели заблокировало бы
// доставку расхода и остановку. Копия при этом занята до конца проверки.
func (s *Service) ReviewTask(ctx context.Context, id string, ref history.TaskRef, stage string, checkOnly bool) error {
	d, err := s.lock(ctx, id)
	if err != nil {
		return err
	}
	if d.busy() {
		d.mu.Unlock()
		return history.ErrTurnRunning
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
		stop()
		cancel(nil)
		d.mu.Lock()
		d.reviewing, d.cancel = false, nil
		close(d.done)
		next := !d.hold && len(d.queue) > 0 && s.base.Err() == nil
		s.emit(d, Event{Kind: EventTask})
		if !next {
			s.wakeFollow(d)
		}
		d.mu.Unlock()
		if next {
			s.sendQueue(d)
		}
	}()
	x, err := s.execution(ctx, id, 0, 0)
	if err != nil {
		return err
	}
	if x.Mode == ModePlan {
		return errors.New("switch to Build mode to run a stage")
	}
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return err
	}
	defer release()
	t, p, st, err := s.activeStage(ctx, id, ref, stage)
	if err != nil {
		return err
	}
	if st.Review == nil {
		return errors.New("select a review stage")
	}
	_, err = s.runReview(ctx, d, x.Repo, t, p, st, checkOnly, true)
	return err
}
