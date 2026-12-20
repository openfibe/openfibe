package workspace

import (
	"context"
	"errors"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// BranchOps — git-операции действий над ветками (интерфейс потребителя).
// Ошибки оборачивают gitx.ErrInvalidBranchName, gitx.ErrBranchMissing,
// gitx.ErrBranchExists или *gitx.GitError.
type BranchOps interface {
	CheckBranchName(ctx context.Context, dir, name string) error
	SwitchBranch(ctx context.Context, dir, name string) error
	CreateBranch(ctx context.Context, dir, name string) error
}

// CopyLocks — замок записи рабочей копии чата, ключ — нормализованный корень.
type CopyLocks interface {
	LockCopy(ctx context.Context, root string) (unlock func(), err error)
}

// branchOpsImpl — реализация BranchOps поверх gitx; locks может быть nil.
type branchOpsImpl struct {
	locks *gitx.WorktreeLocks
}

// NewBranchOps создаёт BranchOps поверх gitx с общим реестром мьютексов worktree.
func NewBranchOps(locks *gitx.WorktreeLocks) BranchOps {
	return &branchOpsImpl{locks: locks}
}

func (b *branchOpsImpl) repo(dir string) *gitx.Repo {
	return gitx.NewRepoShared(dir, b.locks)
}

func (b *branchOpsImpl) CheckBranchName(ctx context.Context, dir, name string) error {
	return b.repo(dir).CheckBranchName(ctx, name)
}

func (b *branchOpsImpl) SwitchBranch(ctx context.Context, dir, name string) error {
	return b.repo(dir).SwitchBranch(ctx, name)
}

func (b *branchOpsImpl) CreateBranch(ctx context.Context, dir, name string) error {
	return b.repo(dir).CreateBranch(ctx, name)
}

// WithBranchOps задаёт BranchOps; возвращает s.
func (s *Service) WithBranchOps(b BranchOps) *Service {
	s.branchOps = b
	return s
}

// WithCopyLocks задаёт замки рабочих копий; nil — без блокировки; возвращает s.
func (s *Service) WithCopyLocks(l CopyLocks) *Service {
	s.copyLocks = l
	return s
}

// Switch переключает рабочую копию dir на существующую локальную ветку.
func (s *Service) Switch(ctx context.Context, dir, branch string) error {
	return s.branchAction(ctx, dir, branch, false)
}

// CreateBranch создаёт ветку name от текущего HEAD и переключается на неё.
func (s *Service) CreateBranch(ctx context.Context, dir, name string) error {
	return s.branchAction(ctx, dir, name, true)
}

// notAvailable — отказ git_failed для проекта, недоступного обзору.
func notAvailable(a Availability) error {
	return &Refusal{Kind: RefusalGitFailed, Err: fmt.Errorf("project is not available: %s", a)}
}

// branchAction — общий порядок действий: обзор, замок копии, повторный обзор
// под замком, проверки, вызов git и разбор его ошибок.
func (s *Service) branchAction(ctx context.Context, dir, name string, create bool) error {
	if s.branchOps == nil {
		return errors.New("branch operations are not configured")
	}
	ov, err := s.Overview(ctx, dir)
	if err != nil {
		return err
	}
	if ov.Availability != Available {
		return notAvailable(ov.Availability)
	}
	if s.copyLocks != nil {
		unlock, lockErr := s.copyLocks.LockCopy(ctx, ov.Root)
		if lockErr != nil {
			return fmt.Errorf("lock working copy: %w", lockErr)
		}
		if unlock != nil {
			defer unlock()
		}
	}
	// Состояние могло измениться, пока ждали замок.
	ov, err = s.Overview(ctx, dir)
	if err != nil {
		return err
	}
	if ov.Availability != Available {
		return notAvailable(ov.Availability)
	}

	if nameErr := s.branchOps.CheckBranchName(ctx, dir, name); nameErr != nil {
		return branchGitRefusal(nameErr)
	}

	cur := currentWorktree(ov)
	if cur != nil && cur.Busy.Kind == BusyWorking {
		return &Refusal{Kind: RefusalBusy, By: cur.Busy.By, RunID: cur.Busy.RunID}
	}

	var target *Branch
	for i := range ov.Branches {
		if ov.Branches[i].Name == name {
			target = &ov.Branches[i]
			break
		}
	}
	if !create && target != nil && target.Current {
		// Уже на этой ветке: git не трогаем.
		return nil
	}
	// Отказы по самой ветке — раньше изменений копии: их коммит не снимет,
	// а «ветка в другом ворктри» ведёт к открытию того ворктри.
	if create {
		if target != nil {
			return &Refusal{Kind: RefusalBranchExists}
		}
	} else {
		if target == nil {
			return &Refusal{Kind: RefusalBranchMissing}
		}
		if target.WorktreePath != "" {
			return &Refusal{Kind: RefusalBranchInOtherWorktr, Path: target.WorktreePath, Missing: target.WorktreeMissing}
		}
	}
	if cur != nil && !cur.ChangesKnown {
		// Изменения копии не прочитались: не переключаем вслепую.
		_, hErr := s.git.HeadState(ctx, cur.Path)
		if hErr == nil {
			hErr = errors.New("cannot read the worktree status")
		}
		return branchGitRefusal(hErr)
	}
	if cur != nil && cur.Tracked > 0 {
		return &Refusal{Kind: RefusalTrackedChanges, Count: cur.Tracked}
	}

	if create {
		err = s.branchOps.CreateBranch(ctx, dir, name)
	} else {
		err = s.branchOps.SwitchBranch(ctx, dir, name)
	}
	if err != nil {
		return branchGitRefusal(err)
	}
	return nil
}

// currentWorktree — текущая рабочая копия обзора (среди обычных или роевых).
func currentWorktree(ov Overview) *Worktree {
	for i := range ov.Worktrees {
		if ov.Worktrees[i].Current {
			return &ov.Worktrees[i]
		}
	}
	for i := range ov.Swarm {
		if ov.Swarm[i].Current {
			return &ov.Swarm[i]
		}
	}
	return nil
}

// branchGitRefusal переводит ошибку gitx в типизированный отказ.
func branchGitRefusal(err error) error {
	var ge *gitx.GitError
	switch {
	case errors.Is(err, gitx.ErrInvalidBranchName):
		return &Refusal{Kind: RefusalInvalidBranchName, Err: err}
	case errors.Is(err, gitx.ErrBranchMissing):
		return &Refusal{Kind: RefusalBranchMissing, Err: err}
	case errors.Is(err, gitx.ErrBranchExists):
		return &Refusal{Kind: RefusalBranchExists, Err: err}
	case errors.As(err, &ge):
		return &Refusal{Kind: RefusalGitFailed, GitStderr: ge.Stderr, Err: err}
	default:
		return &Refusal{Kind: RefusalGitFailed, Err: err}
	}
}
