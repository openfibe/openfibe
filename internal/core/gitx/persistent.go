package gitx

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Checkout — регистрация и фактическое положение HEAD.
type Checkout struct{ Top, Common, GitDir, Prefix, Head, Branch string }

func treeGit(ctx context.Context, root string, args ...string) (string, error) {
	res, err := Run(ctx, root, ownEnv(), nil, args...)
	if err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(string(res.Stderr)))
	}
	return strings.TrimSuffix(string(res.Stdout), "\n"), nil
}

// InspectRegistration читает только регистрацию, даже если у текущей ветки ещё нет коммита.
func InspectRegistration(ctx context.Context, root string) (Checkout, error) {
	return inspectCheckout(ctx, root, false)
}

func InspectCheckout(ctx context.Context, root string) (Checkout, error) {
	return inspectCheckout(ctx, root, true)
}

func inspectCheckout(ctx context.Context, root string, withHead bool) (Checkout, error) {
	var x Checkout
	args := []string{"rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir", "--show-prefix"}
	if withHead {
		args = append(args, "--verify", "HEAD^{commit}")
	}
	raw, err := treeGit(ctx, root, args...)
	if err != nil {
		return x, err
	}
	fields := strings.Split(raw, "\n")
	if withHead && len(fields) != 5 || !withHead && len(fields) != 4 {
		return x, errors.New("cannot identify worktree registration")
	}
	x.Top, x.Common, x.GitDir, x.Prefix = fields[0], fields[1], fields[2], fields[3]
	if !withHead {
		return x, nil
	}
	x.Head = fields[4]
	x.Branch, err = treeGit(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	return x, err
}

// Блокировка общего каталога работает и между разными экземплярами Repo.
func lockRegistry(ctx context.Context, root string) (func(), error) {
	dir, err := treeGit(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open git directory: %w", err)
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("lock worktrees: %w", err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
}

// userData — строки status без служебных данных OpenFibe: игнорируемый каталог
// .fibe (прогоны роя копии) пользовательскими файлами не считается.
func userData(status string) string {
	var keep []string
	for _, line := range strings.Split(status, "\n") {
		if line == "" {
			continue
		}
		if p, ok := strings.CutPrefix(line, "!! "); ok && (strings.HasPrefix(p, ".fibe/") || strings.Contains(p, "/.fibe/")) {
			continue
		}
		keep = append(keep, line)
	}
	return strings.Join(keep, "\n")
}

// Marked — запись .git в dir или выше ("" — нет): без программы git по ней видно,
// что папка может быть репозиторием и общий режим недостоверен.
func Marked(dir string) (string, error) { return dotGit(dir) }

// AddPersistent никогда не подбирает брошенный путь или ветку. HEAD источника
// сверяет вызывающий: восстановление создаёт копию от сохранённого SHA.
func AddPersistent(ctx context.Context, source, path, branch, base string) (Checkout, error) {
	var empty Checkout
	unlock, err := lockRegistry(ctx, source)
	if err != nil {
		return empty, err
	}
	defer unlock()
	src, err := InspectRegistration(ctx, source)
	if err != nil {
		return empty, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return empty, fmt.Errorf("prepare worktree parent: %w", err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || parent != filepath.Dir(path) || strings.HasPrefix(path+string(os.PathSeparator), src.Top+string(os.PathSeparator)) {
		return empty, errors.New("unsafe worktree parent")
	}
	if err = os.Mkdir(path, 0700); err != nil {
		return empty, fmt.Errorf("reserve worktree path: %w", err)
	}
	if _, err = treeGit(ctx, source, "worktree", "add", "--lock", "--reason", "OpenFibe chat", "-b", branch, path, base); err != nil {
		if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
			return empty, fmt.Errorf("create worktree (kept %s): %w", path, err)
		}
		return empty, err
	}
	return InspectCheckout(ctx, filepath.Join(path, src.Prefix))
}

func VerifyPersistent(ctx context.Context, root string, want Checkout) (Checkout, error) {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Checkout{}, fmt.Errorf("locate worktree: %w", err)
	}
	if real != root {
		return Checkout{}, errors.New("worktree path was redirected")
	}
	got, err := InspectCheckout(ctx, root)
	if err != nil {
		return got, err
	}
	if got.Common != want.Common || got.GitDir != want.GitDir || got.Top != want.Top || got.Branch != want.Branch {
		return got, errors.New("worktree registration or branch changed")
	}
	link, err := os.ReadFile(filepath.Join(got.GitDir, "gitdir"))
	if err != nil || strings.TrimSuffix(string(link), "\n") != filepath.Join(got.Top, ".git") {
		return got, errors.New("invalid worktree registration")
	}
	return got, nil
}

func RemovePersistent(ctx context.Context, root string, want Checkout) error {
	unlock, err := lockRegistry(ctx, root)
	if err != nil {
		return err
	}
	defer unlock()
	got, err := VerifyPersistent(ctx, root, want)
	if err != nil {
		return err
	}
	if err = checkIndexVisibility(ctx, got.Top); err != nil {
		return err
	}
	dirty, err := treeGit(ctx, root, "status", "--porcelain=v1", "--untracked-files=all", "--ignored", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	if dirty = userData(dirty); dirty != "" {
		return fmt.Errorf("worktree contains unsaved files: %s", dirty)
	}
	return unregister(ctx, got)
}

// RemoveMissing снимает только проверенную регистрацию исчезнувшего каталога.
func RemoveMissing(ctx context.Context, want Checkout) error {
	unlock, err := lockRegistry(ctx, want.Common)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err := os.Lstat(want.Top); !os.IsNotExist(err) {
		return errors.New("worktree path is no longer missing")
	}
	if filepath.Dir(want.GitDir) != filepath.Join(want.Common, "worktrees") {
		return errors.New("unexpected worktree registration")
	}
	link, err := os.ReadFile(filepath.Join(want.GitDir, "gitdir"))
	if err != nil {
		return fmt.Errorf("check missing worktree registration: %w", err)
	}
	head, err := os.ReadFile(filepath.Join(want.GitDir, "HEAD"))
	if err != nil {
		return fmt.Errorf("check missing worktree branch: %w", err)
	}
	if strings.TrimSuffix(string(link), "\n") != filepath.Join(want.Top, ".git") ||
		strings.TrimSpace(string(head)) != "ref: refs/heads/"+want.Branch {
		return errors.New("missing worktree registration or branch changed")
	}
	return unregister(ctx, want)
}

func unregister(ctx context.Context, got Checkout) error {
	if _, err := treeGit(ctx, got.Common, "worktree", "unlock", got.Top); err != nil {
		return err
	}
	if _, err := treeGit(ctx, got.Common, "worktree", "remove", got.Top); err != nil {
		_, e := treeGit(context.WithoutCancel(ctx), got.Common, "worktree", "lock", got.Top)
		return errors.Join(err, e)
	}
	return nil
}
