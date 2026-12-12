package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/run"
)

// ErrApplyConflict — изменения ветки прогона не ложатся на рабочую копию; ни один файл не изменён.
var ErrApplyConflict = errors.New("the swarm result does not apply to the working copy")

// applyTool — имя действия применения в истории действий (откат).
const applyTool = "apply_swarm"

// ApplyResult — итог применения результата прогона.
type ApplyResult struct {
	Branch string
	// Files — пути, которые меняет ветка.
	Files []string
	// Conflicts — при ErrApplyConflict: файлы, на которые изменения не ложатся.
	Conflicts []string
}

// ApplySwarm переносит изменения ветки прогона в рабочую копию целиком или никак:
// без коммита, без смены ветки и без индекса. Применение — действие диалога:
// откат к сообщению возвращает файлы.
func (s *Service) ApplySwarm(ctx context.Context, id string, runID int64) (ApplyResult, error) {
	d, x, msgs, err := s.revertDialog(ctx, id)
	if err != nil {
		return ApplyResult{}, err
	}
	defer d.mu.Unlock()
	r, err := s.opts.Store.GetRun(ctx, id, runID)
	if err != nil {
		return ApplyResult{}, err
	}
	if r.State != history.RunFinished || r.Status != string(run.StatusReadyForReview) && r.Status != string(run.StatusReadyForReviewUnjudged) {
		return ApplyResult{}, fmt.Errorf("swarm run %d has no winner to apply (state %s, status %q)", runID, r.State, r.Status)
	}
	res := ApplyResult{Branch: "fibe/" + r.TaskID}
	// Пути ветки — от корня репозитория, снимки — только проекта.
	if prefix, err := gitOut(ctx, x.Repo, nil, "rev-parse", "--show-prefix"); err != nil || strings.TrimSpace(string(prefix)) != "" {
		return res, errors.Join(err, fmt.Errorf("apply swarm run %d: the project is a subdirectory of its repository; apply branch %s from the repository root with git", runID, res.Branch))
	}
	if _, err := gitOut(ctx, x.Repo, nil, "rev-parse", "--verify", "-q", "refs/heads/"+res.Branch+"^{commit}"); err != nil {
		return res, fmt.Errorf("apply swarm run %d: branch %s is gone", runID, res.Branch)
	}
	diff, err := gitOut(ctx, x.Repo, nil, "diff", "--binary", "--full-index", "--no-color", "--no-ext-diff", r.Base, "refs/heads/"+res.Branch, "--")
	if err != nil {
		return res, fmt.Errorf("apply swarm run %d: %w", runID, err)
	}
	if len(diff) == 0 {
		return res, fmt.Errorf("apply swarm run %d: branch %s has no changes", runID, res.Branch)
	}
	names, err := gitOut(ctx, x.Repo, nil, "diff", "--name-only", "-z", "--no-renames", r.Base, "refs/heads/"+res.Branch, "--")
	if err != nil {
		return res, fmt.Errorf("apply swarm run %d: %w", runID, err)
	}
	res.Files = slices.DeleteFunc(strings.Split(string(names), "\x00"), func(p string) bool { return p == "" })

	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return res, err
	}
	defer release()
	if out, err := gitx.Run(ctx, x.Repo, nil, diff, "apply", "--check", "-"); err != nil || out.ExitCode != 0 {
		res.Conflicts = applyConflicts(string(out.Stderr))
		return res, fmt.Errorf("%w: branch %s, files: %s", ErrApplyConflict, res.Branch, strings.Join(res.Conflicts, ", "))
	}
	repo, err := s.snapshots(ctx, x.Repo)
	if err != nil {
		return res, err
	}
	keep := keepRef(id)
	before, err := repo.Take(ctx, keep, res.Files)
	if err != nil {
		return res, fmt.Errorf("snapshot before applying, nothing was applied: %w", err)
	}
	head := userHead(ctx, x.Repo)
	if out, err := gitx.Run(ctx, x.Repo, nil, diff, "apply", "-"); err != nil || out.ExitCode != 0 {
		// git apply без --reject не пишет ничего, если не лёг хоть один файл.
		return res, errors.Join(err, fmt.Errorf("apply swarm run %d: %s", runID, strings.TrimSpace(string(out.Stderr))))
	}
	bg := context.WithoutCancel(ctx)
	after, err := repo.Take(bg, keep, res.Files)
	if err != nil {
		return res, fmt.Errorf("applied, but the snapshot after failed, so it cannot be reverted: %w", err)
	}
	var last int64
	if len(msgs) > 0 {
		last = msgs[len(msgs)-1].ID
	}
	a := history.Action{SessionID: id, Message: last, Tool: applyTool, Before: before.Tree, After: after.Tree, Head: head}
	if _, err := s.opts.Store.AddAction(bg, a); err != nil {
		return res, fmt.Errorf("applied, but it is not recorded for rollback: %w", err)
	}
	s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("the changes of %s are applied to the working copy: %s", res.Branch, strings.Join(res.Files, ", "))})
	return res, nil
}

// gitOut — вывод git; ненулевой код — ошибка с его stderr.
func gitOut(ctx context.Context, repo string, stdin []byte, args ...string) ([]byte, error) {
	out, err := gitx.Run(ctx, repo, nil, stdin, args...)
	if err != nil {
		return nil, err
	}
	if out.ExitCode != 0 {
		return nil, fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out.Stderr)))
	}
	return out.Stdout, nil
}

// applyConflicts — файлы из отказа git apply --check.
func applyConflicts(stderr string) []string {
	var files []string
	for _, line := range strings.Split(stderr, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "error: ")
		if !ok {
			continue
		}
		if p, ok := strings.CutPrefix(rest, "patch failed: "); ok {
			if i := strings.LastIndex(p, ":"); i > 0 {
				p = p[:i]
			}
			files = append(files, p)
			continue
		}
		if i := strings.Index(rest, ": "); i > 0 {
			files = append(files, rest[:i])
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}
