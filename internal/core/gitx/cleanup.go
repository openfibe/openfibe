package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Git status и worktree remove доверяют обоим флагам и могут пропустить
// несохранённую правку. Не меняем индекс даже при отказе.
func checkIndexVisibility(ctx context.Context, top string) error {
	raw, err := treeGit(ctx, top, "--no-optional-locks", "ls-files", "-v", "-z")
	if err != nil {
		return fmt.Errorf("check worktree index flags: %w", err)
	}
	var hidden []string
	for _, entry := range strings.Split(raw, "\x00") {
		// -v выводит S для skip-worktree и нижний регистр для assume-unchanged.
		if len(entry) >= 3 && (entry[0] == 'S' || entry[0] >= 'a' && entry[0] <= 'z') {
			hidden = append(hidden, entry[2:])
		}
	}
	if len(hidden) > 0 {
		return fmt.Errorf("check files hidden by assume-unchanged or skip-worktree before removing the copy: %s", strings.Join(hidden, ", "))
	}
	return nil
}

// CheckRemoval проверяет весь worktree, в том числе игнорируемые файлы вне проекта.
func CheckRemoval(ctx context.Context, root string, want Checkout) (Checkout, error) {
	got, err := VerifyPersistent(ctx, root, want)
	if err != nil {
		return got, err
	}
	entries, err := NewRepo(root).Worktrees(ctx)
	if err != nil {
		return got, err
	}
	found := false
	for _, w := range entries {
		if w.Path == got.Top {
			found = !w.Main && w.Locked && w.LockReason == "OpenFibe chat" && w.Branch == want.Branch && w.HEAD == got.Head
		} else if strings.HasPrefix(w.Path, got.Top+string(filepath.Separator)) {
			return got, fmt.Errorf("nested worktree: %s", w.Path)
		}
	}
	if !found {
		return got, errors.New("check the chat worktree registration and lock")
	}
	if err := checkIndexVisibility(ctx, got.Top); err != nil {
		return got, err
	}
	raw, err := treeGit(ctx, got.Top, "--no-optional-locks", "status", "--porcelain=v1", "--no-renames", "--untracked-files=all", "--ignored", "--ignore-submodules=none", "-z")
	if err != nil {
		return got, err
	}
	var dirty []string
	for _, p := range strings.Split(raw, "\x00") {
		if p == "" || (strings.HasPrefix(p, "!! "+got.Prefix+".fibe/runs/") || strings.HasPrefix(p, "?? "+got.Prefix+".fibe/runs/")) {
			continue
		}
		dirty = append(dirty, p)
	}
	if len(dirty) > 0 {
		return got, fmt.Errorf("worktree contains unsaved files: %s", strings.Join(dirty, ", "))
	}
	return got, nil
}

// RemoveConfirmed держит общий замок от последней проверки до снятия регистрации.
func RemoveConfirmed(ctx context.Context, root string, want Checkout, check func() error) error {
	release, err := lockRegistry(ctx, root)
	if err != nil {
		return err
	}
	defer release()
	got, err := CheckRemoval(ctx, root, want)
	if err != nil {
		return err
	}
	if got.Head != want.Head {
		return errors.New("worktree HEAD changed")
	}
	if err = check(); err != nil {
		return err
	}
	// Ранний сбой прогона может оставить отчёт ещё до создания info/exclude.
	ignore, err := os.CreateTemp("", "fibe-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(ignore.Name())
	_, err = ignore.WriteString(".fibe/runs/\n")
	if e := errors.Join(err, ignore.Close()); e != nil {
		return e
	}
	if err = checkIndexVisibility(ctx, got.Top); err != nil {
		return err
	}
	if _, err = treeGit(ctx, got.Common, "worktree", "unlock", got.Top); err != nil {
		return err
	}
	if _, err = treeGit(ctx, got.Common, "-c", "core.excludesFile="+ignore.Name(), "worktree", "remove", got.Top); err != nil {
		_, lockErr := treeGit(context.WithoutCancel(ctx), got.Common, "worktree", "lock", "--reason", "OpenFibe chat", got.Top)
		return errors.Join(err, lockErr)
	}
	return nil
}

func DeleteMerged(ctx context.Context, root string, target LocalBranch, branches []LocalBranch) error {
	if len(branches) == 0 {
		return nil
	}
	release, err := lockRegistry(ctx, root)
	if err != nil {
		return err
	}
	defer release()
	current, err := InspectCheckout(ctx, root)
	if err != nil {
		return err
	}
	if current.Branch != target.Name || current.Head != target.SHA || current.Branch == "HEAD" {
		return errors.New("destination changed")
	}
	repo := NewRepo(root)
	trees, err := repo.Worktrees(ctx)
	if err != nil {
		return err
	}
	var input strings.Builder
	fmt.Fprintf(&input, "start\nverify refs/heads/%s %s\n", target.Name, target.SHA)
	for _, b := range branches {
		if b.Name == target.Name || b.Name == "dev" || b.Name == "main" || !strings.HasPrefix(b.Name, "fibe/") || len(b.SHA) != len(target.SHA) || strings.ContainsAny(b.Name+b.SHA, " \t\n\r") {
			return fmt.Errorf("refuse to delete branch %q", b.Name)
		}
		for _, w := range trees {
			if b.Name == w.Branch {
				return fmt.Errorf("branch %s is in use", b.Name)
			}
		}
		if ok, e := repo.IsMerged(ctx, b.SHA, target.SHA); e != nil || !ok {
			return errors.Join(e, fmt.Errorf("branch %s is not merged", b.Name))
		}
		fmt.Fprintf(&input, "delete refs/heads/%s %s\n", b.Name, b.SHA)
	}
	input.WriteString("prepare\ncommit\n")
	res, err := Run(ctx, root, ownEnv(), []byte(input.String()), "update-ref", "--no-deref", "--stdin")
	if err != nil {
		return fmt.Errorf("delete confirmed branches: %w (%s)", err, res.Stderr)
	}
	return nil
}
