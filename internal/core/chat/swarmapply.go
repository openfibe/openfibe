package chat

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/snapshot"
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
	x, err = s.execution(ctx, id, runID, 0)
	if err != nil {
		return ApplyResult{}, err
	}
	r, err := s.opts.Store.GetRun(ctx, id, runID)
	if err != nil {
		return ApplyResult{}, err
	}
	if r.State != history.RunFinished || r.Status != string(run.StatusReadyForReview) && r.Status != string(run.StatusReadyForReviewUnjudged) {
		return ApplyResult{}, fmt.Errorf("swarm run %d has no winner to apply (state %s, status %q)", runID, r.State, r.Status)
	}
	release, err := s.copyLock(ctx, x.Repo)
	if err != nil {
		return ApplyResult{}, err
	}
	defer release()
	v, e := s.SpecStatus(ctx, id)
	if e != nil {
		return ApplyResult{}, e
	}
	if v.State == "" || v.State == "cancelled" {
		r.ResultSHA = ""
	} else if r.Applied {
		return ApplyResult{}, errors.New("run already applied")
	}
	res, diff, err := prepareWinner(ctx, x, r)
	if err != nil {
		return res, err
	}
	return s.applyChatPatch(ctx, d, x, msgs, r, res, diff, nil)
}

func (s *Service) applyChatPatch(ctx context.Context, d *dialog, x history.Session, msgs []history.Message, r history.Run, res ApplyResult, diff []byte, local *history.LocalAttempt) (ApplyResult, error) {
	id := d.id
	repo, err := s.snapshots(ctx, x.Repo)
	if err != nil {
		return res, err
	}
	keep := keepRef(id)
	before, err := repo.Take(ctx, keep, res.Files)
	if err != nil {
		return res, fmt.Errorf("snapshot before applying, nothing was applied: %w", err)
	}
	var last int64
	if len(msgs) > 0 {
		last = msgs[len(msgs)-1].ID
	}
	if local != nil {
		if len(before.Missed) > 0 {
			return res, errors.New("cannot snapshot local files")
		}
		local.Error = ""
		local.Permissions = map[string]uint32{}
		for _, f := range local.Files {
			fi, e := os.Lstat(filepath.Join(x.Repo, f))
			if e != nil {
				return res, fmt.Errorf("read local file permissions: %w", e)
			}
			local.Permissions[f] = uint32(fi.Mode().Perm())
		}
		if len(blockedParents(x.Repo, []string{".fibe/temp"})) > 0 {
			return res, errors.New("invalid local exchange root")
		}
		dir, e := os.MkdirTemp(filepath.Join(x.Repo, ".fibe"), "local-apply-")
		if e != nil {
			return res, fmt.Errorf("prepare local exchange: %w", e)
		}
		local.ExchangeDir = filepath.Base(dir)
		local.IndexPending = true
		local.BeforeTree, local.ApplyMessage, local.State = before.Tree, last, "applying"
		if err = s.publishLocal(d, *local); err != nil {
			return res, err
		}
	}
	progress, progressErr := s.TaskReadiness(ctx, id)
	head := userHead(ctx, x.Repo)
	defer s.emit(d, Event{Kind: EventTask})
	if local != nil {
		guard, e := guardLocalIndex(ctx, x.Repo, local.ExchangeDir, local.Base)
		if e != nil {
			local.IndexPending = guard.pending
			return res, e
		}
		defer func() {
			if e := guard.release(); e != nil {
				s.emit(d, Event{Kind: EventNotice, Notice: e.Error()})
			} else {
				local.IndexPending = false
			}
		}()
		err = installLocal(ctx, x.Repo, *local)
	} else {
		if e := s.guardSpecPatch(ctx, id, r, diff); e != nil {
			return res, e
		}
		err = s.applyWinner(ctx, x.Repo, r, res, diff, repo, before.Tree)
	}
	if err != nil {
		return res, err
	}
	bg := context.WithoutCancel(ctx)
	after, err := repo.TakeAfter(bg, keep, res.Files, before)
	if err != nil {
		return res, fmt.Errorf("applied, but the snapshot after failed, so it cannot be reverted: %w", err)
	}
	a := history.Action{SessionID: id, Message: last, Tool: applyTool, Before: before.Tree, After: after.Tree, Head: head}
	if local != nil {
		if err = verifyInstalled(x.Repo, *local); err != nil {
			return res, err
		}
		_, err = s.opts.Store.AddLocalAction(bg, a, local.Turn)
	} else {
		_, err = s.opts.Store.AddAction(bg, a)
	}
	if err != nil {
		return res, fmt.Errorf("applied, but it is not recorded for rollback: %w", err)
	}
	if progressErr == nil && progress.TaskID != 0 && progress.Status != Unassessed {
		var current StageInputs
		current, progressErr = CaptureStageInputs(bg, x.Repo)
		if progressErr == nil {
			progressErr = s.opts.Store.SaveTaskWork(bg, id, progress.TaskID, history.TaskWork{Head: head, Inputs: current.Hash, External: progress.ExternalChanges})
		}
	}
	if progressErr != nil {
		s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("refresh task after applying changes: %v", progressErr)})
	}
	s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("the changes of %s are applied to the working copy: %s", res.Branch, strings.Join(res.Files, ", "))})
	return res, nil
}

// restoreFiles возвращает пути paths к снимку tree.
func restoreFiles(ctx context.Context, repo *snapshot.Repo, tree string, paths []string) error {
	entries, err := repo.Entries(ctx, tree, paths)
	if err != nil {
		return fmt.Errorf("restore the working copy: %w", err)
	}
	writes := make([]snapshot.Write, 0, len(paths))
	for _, p := range paths {
		writes = append(writes, snapshot.Write{Path: p, Entry: entries[p]})
	}
	var errs []error
	for _, w := range repo.Apply(ctx, writes) {
		errs = append(errs, w.Err)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("restore the working copy: %w", err)
	}
	return nil
}

// blockedParents — пути ветки, у которых в рабочей копии на месте каталога файл.
func blockedParents(root string, paths []string) []string {
	var out []string
	for _, p := range paths {
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			if info, err := os.Lstat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && !info.IsDir() {
				out = append(out, dir)
				break
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// gitOut — вывод git; ненулевой код — ошибка с его stderr.
func gitOut(ctx context.Context, repo string, stdin []byte, args ...string) ([]byte, error) {
	out, err := gitx.Run(ctx, repo, gitx.WorktreeEnv(), stdin, args...)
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

func prepareWinner(ctx context.Context, x history.Session, r history.Run) (ApplyResult, []byte, error) {
	runID := r.ID
	res := ApplyResult{Branch: "fibe/" + r.TaskID}
	// Пути ветки — от корня репозитория, снимки — только проекта.
	if prefix, err := gitOut(ctx, x.Repo, nil, "rev-parse", "--show-prefix"); err != nil || strings.TrimSpace(string(prefix)) != "" {
		return res, nil, errors.Join(err, fmt.Errorf("apply swarm run %d: the project is a subdirectory of its repository; apply branch %s from the repository root with git", runID, res.Branch))
	}
	tip, err := gitOut(ctx, x.Repo, nil, "rev-parse", "--verify", "-q", "refs/heads/"+res.Branch+"^{commit}")
	if err != nil {
		return res, nil, fmt.Errorf("apply swarm run %d: branch %s is gone", runID, res.Branch)
	}
	sha := strings.TrimSpace(string(tip))
	if r.ResultSHA != "" && sha != r.ResultSHA {
		return res, nil, errors.New("swarm branch changed since the run")
	}
	diff, err := gitOut(ctx, x.Repo, nil, "diff", "--binary", "--full-index", "--no-color", "--no-ext-diff", r.Base, sha, "--")
	if err != nil {
		return res, nil, fmt.Errorf("apply swarm run %d: %w", runID, err)
	}
	if len(diff) == 0 {
		return res, nil, fmt.Errorf("apply swarm run %d: branch %s has no changes", runID, res.Branch)
	}
	names, err := gitOut(ctx, x.Repo, nil, "diff", "--name-only", "-z", "--no-renames", r.Base, sha, "--")
	if err != nil {
		return res, nil, fmt.Errorf("apply swarm run %d: %w", runID, err)
	}
	res.Files = slices.DeleteFunc(strings.Split(string(names), "\x00"), func(p string) bool { return p == "" })
	// Кандидат пишет без запрета .fibe: конфиг в другом написании имени увёл бы
	// следующий ход диалога на чужой сервер (решение 29).
	var fibe []string
	for _, p := range res.Files {
		if first, _, _ := strings.Cut(p, "/"); tools.IsFibeName(first) {
			fibe = append(fibe, p)
		}
	}
	if len(fibe) > 0 {
		return res, nil, fmt.Errorf("apply swarm run %d: branch %s writes to .fibe, which a chat never changes: %s", runID, res.Branch, strings.Join(fibe, ", "))
	}

	if out, err := gitx.Run(ctx, x.Repo, gitx.WorktreeEnv(), diff, "apply", "--check", "-"); err != nil || out.ExitCode != 0 {
		res.Conflicts = applyConflicts(string(out.Stderr))
		return res, nil, fmt.Errorf("%w: branch %s, files: %s", ErrApplyConflict, res.Branch, strings.Join(res.Conflicts, ", "))
	}
	// --check не видит файла на месте каталога ветки, а git apply удалил бы
	// изменяемые файлы раньше, чем споткнулся о него.
	if blocked := blockedParents(x.Repo, res.Files); len(blocked) > 0 {
		res.Conflicts = blocked
		return res, nil, fmt.Errorf("%w: branch %s needs directories where the working copy has files: %s", ErrApplyConflict, res.Branch, strings.Join(blocked, ", "))
	}
	return res, diff, nil
}
func (s *Service) applyWinner(ctx context.Context, root string, r history.Run, res ApplyResult, diff []byte, repo *snapshot.Repo, tree string) error {
	if out, err := gitx.Run(ctx, root, gitx.WorktreeEnv(), diff, "apply", "-"); err != nil || out.ExitCode != 0 {
		// git apply сначала удаляет изменяемые файлы, потом пишет: сбой посередине
		// (нет места, нет прав) оставляет копию наполовину. Файлы ветки — как до него.
		failed := errors.Join(err, fmt.Errorf("apply swarm run %d: %s", r.ID, strings.TrimSpace(string(out.Stderr))))
		return errors.Join(failed, restoreFiles(context.WithoutCancel(ctx), repo, tree, res.Files))
	}
	bg := context.WithoutCancel(ctx)
	if err := s.opts.Store.AcceptRunAuthors(bg, r.SessionID, r.ID); err != nil {
		return errors.Join(err, restoreFiles(bg, repo, tree, res.Files))
	}
	return nil
}
