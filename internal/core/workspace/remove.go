package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// RemoveOps — git-операции удаления рабочей копии и подсчёта коммитов.
type RemoveOps interface {
	RemoveWorktree(ctx context.Context, dir, wtPath string, force bool) error
	CountUnmerged(ctx context.Context, dir, head, baseRef string) (int, error)
	CountUnreachable(ctx context.Context, dir, oid, baseRef string) (int, error)
}

// removeOpsImpl — реализация RemoveOps поверх gitx; locks может быть nil.
type removeOpsImpl struct {
	locks *gitx.WorktreeLocks
}

// NewRemoveOps создаёт RemoveOps поверх gitx с общим реестром мьютексов.
func NewRemoveOps(locks *gitx.WorktreeLocks) RemoveOps {
	return &removeOpsImpl{locks: locks}
}

func (o *removeOpsImpl) RemoveWorktree(ctx context.Context, dir, wtPath string, force bool) error {
	return gitx.NewRepoShared(dir, o.locks).RemoveWorktree(ctx, wtPath, force)
}

func (o *removeOpsImpl) CountUnmerged(ctx context.Context, dir, head, baseRef string) (int, error) {
	return gitx.NewRepoShared(dir, o.locks).CountUnmerged(ctx, head, baseRef)
}

func (o *removeOpsImpl) CountUnreachable(ctx context.Context, dir, oid, baseRef string) (int, error) {
	return gitx.NewRepoShared(dir, o.locks).CountUnreachable(ctx, oid, baseRef)
}

// WithRemoveOps задаёт RemoveOps; возвращает s.
func (s *Service) WithRemoveOps(o RemoveOps) *Service {
	s.removeOps = o
	return s
}

// RemovalPlan — план удаления рабочей копии для подтверждения.
type RemovalPlan struct {
	Path     string
	Force    bool
	HEAD     string
	Branch   string
	Warnings []Warning
}

// removeGitRefusal — отказ git_failed со stderr, если он есть.
func removeGitRefusal(err error) error {
	var ge *gitx.GitError
	ref := &Refusal{Kind: RefusalGitFailed, Err: err}
	if errors.As(err, &ge) {
		ref.GitStderr = ge.Stderr
	}
	return ref
}

// PlanRemove строит план удаления копии path или отказывает.
func (s *Service) PlanRemove(ctx context.Context, dir, path string) (RemovalPlan, error) {
	if s.removeOps == nil {
		return RemovalPlan{}, errors.New("remove operations are not configured")
	}
	ov, err := s.Overview(ctx, dir)
	if err != nil {
		return RemovalPlan{}, err
	}
	if ov.Availability != Available {
		return RemovalPlan{}, notAvailable(ov.Availability)
	}
	want := normalize(path)
	all := make([]Worktree, 0, len(ov.Worktrees)+len(ov.Swarm))
	all = append(all, ov.Worktrees...)
	all = append(all, ov.Swarm...)
	var w *Worktree
	for i := range all {
		if all[i].Path == want {
			w = &all[i]
			break
		}
	}
	if w == nil {
		return RemovalPlan{}, &Refusal{Kind: RefusalStateChanged}
	}
	switch {
	case w.Main:
		return RemovalPlan{}, &Refusal{Kind: RefusalMainWorktree}
	case w.Current:
		return RemovalPlan{}, &Refusal{Kind: RefusalCurrentWorktree}
	case w.Locked:
		return RemovalPlan{}, &Refusal{Kind: RefusalLocked}
	case w.Busy.Kind == BusyWorking:
		return RemovalPlan{}, &Refusal{Kind: RefusalBusy, By: w.Busy.By, RunID: w.Busy.RunID}
	case w.Missing:
		return RemovalPlan{}, &Refusal{Kind: RefusalStateChanged, Reason: "missing"}
	case w.Broken:
		return RemovalPlan{}, &Refusal{Kind: RefusalStateChanged, Reason: "broken"}
	}
	for _, o := range all {
		if o.Path != w.Path && strings.HasPrefix(o.Path, w.Path+"/") {
			return RemovalPlan{}, &Refusal{Kind: RefusalNestedWorktree, Path: o.Path}
		}
	}
	if sw := w.Swarm; sw != nil {
		if !sw.Linked {
			return RemovalPlan{}, &Refusal{Kind: RefusalSwarmLinkUnknown, Reason: sw.Reason}
		}
		if sw.Protected {
			return RemovalPlan{}, &Refusal{Kind: RefusalSwarmRunProtected, RunID: sw.RunID, State: sw.State}
		}
	}
	if !w.ChangesKnown {
		// Сводка не смогла прочитать изменения копии: повторяем чтение, чтобы
		// отказ нёс исходную ошибку git, а не пустую причину.
		_, hErr := s.git.HeadState(ctx, w.Path)
		if hErr == nil {
			hErr = errors.New("cannot read the worktree status")
		}
		return RemovalPlan{}, removeGitRefusal(hErr)
	}
	plan := RemovalPlan{Path: w.Path, HEAD: w.HEAD, Branch: w.Branch}
	if w.Changes > 0 {
		if w.Swarm == nil || len(w.Sessions) != 0 {
			return RemovalPlan{}, &Refusal{Kind: RefusalUncommittedChanges, Count: w.Changes}
		}
		plan.Force = true
		plan.Warnings = append(plan.Warnings, Warning{Kind: WarningLosesChanges, Count: w.Changes})
	}
	plan.Warnings = append(plan.Warnings, Warning{Kind: WarningLosesIgnored})

	var base gitx.BaseBranch
	baseFound := false
	if s.inspector != nil {
		// Сбой определения базы — не «базы нет»: подтверждение сообщило бы
		// неверный факт, поэтому удаление отказывает.
		b, ok, bErr := s.inspector.DetectBase(ctx, dir)
		if bErr != nil {
			return RemovalPlan{}, removeGitRefusal(bErr)
		}
		base, baseFound = b, ok
	}
	// Без HEAD (ветка копии без коммитов) считать нечего — как в PlanPrune.
	if baseFound && w.HEAD != "" {
		n, cErr := s.removeOps.CountUnmerged(ctx, w.Path, w.HEAD, base.Ref)
		if cErr != nil {
			return RemovalPlan{}, removeGitRefusal(cErr)
		}
		if n > 0 {
			plan.Warnings = append(plan.Warnings, Warning{Kind: WarningUnmergedCommits, Count: n, Base: base.Name})
		}
	} else if !baseFound {
		plan.Warnings = append(plan.Warnings, Warning{Kind: WarningNoBase})
	}
	if w.Detached && w.HEAD != "" {
		ref := ""
		if baseFound {
			ref = base.Ref
		}
		n, cErr := s.removeOps.CountUnreachable(ctx, w.Path, w.HEAD, ref)
		if cErr != nil {
			return RemovalPlan{}, removeGitRefusal(cErr)
		}
		if n > 0 {
			plan.Warnings = append(plan.Warnings, Warning{Kind: WarningDetachedUnreachable, Count: n})
		}
	}
	return plan, nil
}

// RemoveWorktree удаляет копию по плану после повторной проверки под замком.
func (s *Service) RemoveWorktree(ctx context.Context, dir string, plan RemovalPlan) error {
	path := normalize(plan.Path)
	if s.copyLocks != nil {
		unlock, err := s.copyLocks.LockCopy(ctx, path)
		if err != nil {
			return fmt.Errorf("lock working copy: %w", err)
		}
		if unlock != nil {
			defer unlock()
		}
	}
	fresh, err := s.PlanRemove(ctx, dir, path)
	if err != nil {
		return err
	}
	if fresh.Path != path || fresh.Force != plan.Force || fresh.HEAD != plan.HEAD ||
		fresh.Branch != plan.Branch || !slices.Equal(fresh.Warnings, plan.Warnings) {
		return &Refusal{Kind: RefusalStateChanged}
	}
	if err := s.removeOps.RemoveWorktree(ctx, dir, fresh.Path, plan.Force); err != nil {
		return removeGitRefusal(err)
	}
	return nil
}
