package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ErrUnparsedPrune — вывод git worktree prune содержит строку unexpected формата.
var ErrUnparsedPrune = errors.New("unexpected git worktree prune output")

// AddWorktreeBranch создаёт связанную рабочую копию dir с новой веткой branch
// от refs/heads/<from>. Каталог обязан быть абсолютным: при относительном
// пути git не запускается. Отказ git — *GitError; implicit prune нет.
func (r *Repo) AddWorktreeBranch(ctx context.Context, dir, branch, from string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("worktree directory must be absolute: %s", dir)
	}
	// Имя с ведущим «-» git принял бы за опцию: проверяем, как у CreateBranch.
	if err := r.CheckBranchName(ctx, branch); err != nil {
		return err
	}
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
	// git создаёт ветку до проверки каталога: при отказе она остаётся.
	// Удаляем только ветку, созданную этим вызовом: её не было (show-ref
	// ответил кодом 1, а не сбоем) и она всё ещё указывает на коммит from.
	refRes, refErr := r.hsGit(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	existed := refErr == nil
	if refErr != nil && (refRes.ExitCode != 1 || ctx.Err() != nil) {
		return hsErr("git show-ref", refRes, refErr)
	}
	fromRes, err := r.hsGit(ctx, "rev-parse", "--verify", "refs/heads/"+from+"^{commit}")
	if err != nil {
		return hsErr("git rev-parse", fromRes, err)
	}
	fromSHA := strings.TrimSpace(string(fromRes.Stdout))
	res, err := r.hsGit(ctx, "worktree", "add", "-b", branch, dir, "refs/heads/"+from)
	if err != nil {
		addErr := hsErr("git worktree add", res, err)
		if !existed {
			// Откат — и при отменённом контексте вызова.
			cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if dres, dErr := r.hsGit(cctx, "update-ref", "-d", "refs/heads/"+branch, fromSHA); dErr != nil {
				if _, gone := r.hsGit(cctx, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); gone != nil {
					return addErr // ветки нет — откатывать нечего
				}
				return errors.Join(addErr, hsErr("roll back branch "+branch, dres, dErr))
			}
		}
		return addErr
	}
	return nil
}

// RemoveWorktree снимает регистрацию рабочей копии dir; --force передаётся
// только при force=true. Отказ git — *GitError; implicit prune нет.
func (r *Repo) RemoveWorktree(ctx context.Context, dir string, force bool) error {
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
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, "--", dir)
	res, err := r.hsGit(ctx, args...)
	if err != nil {
		return hsErr("git worktree remove", res, err)
	}
	return nil
}

// PruneCandidate — регистрация, которую git worktree prune намерен удалить:
// ID — имя каталога <common>/worktrees/<ID>, Reason — текст причины git,
// Path — путь копии из файла gitdir (пусто, если файла нет или он не читается).
type PruneCandidate struct {
	ID     string
	Reason string
	Path   string
}

// parsePruneDryRunLine разбирает одну строку вывода prune --dry-run --verbose
// вида «Removing worktrees/<ID>: <reason>»; прочая строка — ошибка с
// ErrUnparsedPrune.
func parsePruneDryRunLine(line string) (PruneCandidate, error) {
	rest, ok := strings.CutPrefix(line, "Removing worktrees/")
	if !ok {
		return PruneCandidate{}, fmt.Errorf("%w: %q", ErrUnparsedPrune, line)
	}
	id, reason, ok := strings.Cut(rest, ": ")
	if !ok || id == "" {
		return PruneCandidate{}, fmt.Errorf("%w: %q", ErrUnparsedPrune, line)
	}
	return PruneCandidate{ID: id, Reason: reason}, nil
}

// PruneDryRun перечисляет регистрации, которые prune удалил бы, и пути копий
// из файлов gitdir; ничего не удаляет. Пустой вывод — пустой срез; unexpected
// строка — *GitError с Err, оборачивающим ErrUnparsedPrune.
func (r *Repo) PruneDryRun(ctx context.Context) ([]PruneCandidate, error) {
	const op = "git worktree prune --dry-run"
	res, err := r.hsGit(ctx, "worktree", "prune", "--dry-run", "--verbose", "--expire", "now")
	if err != nil {
		return nil, hsErr(op, res, err)
	}
	// git печатает строки dry-run в stderr (и иногда в stdout) — разбор общий.
	out := string(res.Stdout) + string(res.Stderr)
	var cands []PruneCandidate
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		c, pErr := parsePruneDryRunLine(line)
		if pErr != nil {
			return nil, &GitError{Op: op, Stderr: out, Err: pErr}
		}
		cands = append(cands, c)
	}
	// Путь копии — из файла gitdir регистрации; ссылка на него не резолвится.
	commonDir, err := r.revParsePath(ctx, "--git-common-dir")
	if err != nil {
		return nil, err
	}
	// git для «каталога копии нет» и «нет файла .git» печатает одну фразу;
	// когда каталог на месте, а файла gitdir нет, причину уточняем.
	for i := range cands {
		data, rErr := os.ReadFile(filepath.Join(commonDir, "worktrees", cands[i].ID, "gitdir"))
		if rErr != nil {
			cands[i].Path = ""
			continue
		}
		p := strings.TrimSuffix(strings.TrimRight(string(data), "\r\n"), "/.git")
		// Не абсолютный путь — путь копии неизвестен (вызывающий откажет).
		if !filepath.IsAbs(p) {
			p = ""
		}
		cands[i].Path = p
		if p != "" && strings.Contains(cands[i].Reason, "non-existent location") {
			if _, dErr := os.Stat(p); dErr == nil {
				if _, gErr := os.Stat(filepath.Join(p, ".git")); gErr != nil {
					cands[i].Reason = "gitdir file does not exist"
				}
			}
		}
	}
	return cands, nil
}

// Prune удаляет устаревшие регистрации (как git worktree prune --expire now)
// под блокировками add/remove; отказ git — *GitError.
func (r *Repo) Prune(ctx context.Context) error {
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

// RegisteredAt возвращает время регистрации связанной рабочей копии — mtime
// файла commondir в <git-dir>; для основной копии — (zero, false, nil).
// Только чтение: commondir не изменяется.
func (r *Repo) RegisteredAt(ctx context.Context) (time.Time, bool, error) {
	gitDir, err := r.revParsePath(ctx, "--git-dir")
	if err != nil {
		return time.Time{}, false, err
	}
	commonDir, err := r.revParsePath(ctx, "--git-common-dir")
	if err != nil {
		return time.Time{}, false, err
	}
	if gitDir == commonDir {
		return time.Time{}, false, nil
	}
	fi, err := os.Stat(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return time.Time{}, false, err
	}
	return fi.ModTime(), true, nil
}
