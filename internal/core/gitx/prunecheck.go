package gitx

import (
	"context"
	"os"
	"path/filepath"
)

// Контракт check: вызывается под обеими блокировками и не должен вызывать
// методы Repo, которые их берут (Prune, PruneChecked, AddWorktreeBranch,
// RemoveWorktree, LockWorktrees) — мьютексы не реентерабельны.
//
// PruneChecked под теми же блокировками, что Prune и AddWorktreeBranch
// (LockWorktrees, затем lockRegistry в том же порядке, обе на весь вызов),
// выполняет dry run (PruneDryRun, блокировки не берёт) и передаёт
// кандидатов check; ненулевая ошибка check возвращается как есть и ничего
// не удаляется; иначе выполняет git worktree prune --expire now и
// восстанавливает каталог <common>/worktrees, как Prune.
func (r *Repo) PruneChecked(ctx context.Context, check func([]PruneCandidate) error) error {
	unlockWt, err := r.LockWorktrees(ctx)
	if err != nil {
		return err
	}
	defer unlockWt()
	unlock, err := lockRegistry(ctx, r.Root)
	if err != nil {
		return err
	}
	defer unlock()
	cands, err := r.PruneDryRun(ctx)
	if err != nil {
		return err
	}
	// Отказ check: регистрации не трогаем, ошибка уходит вызывающему как есть.
	if cErr := check(cands); cErr != nil {
		return cErr
	}
	res, err := r.hsGit(ctx, "worktree", "prune", "--expire", "now")
	if err != nil {
		return hsErr("git worktree prune", res, err)
	}
	// git снимает и пустой каталог worktrees; восстанавливаем его, чтобы
	// вызывающий видел пустой список регистраций, а не отсутствующий каталог.
	commonDir, err := r.revParsePath(ctx, "--git-common-dir")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(commonDir, "worktrees"), 0o755); err != nil {
		return err
	}
	return nil
}
