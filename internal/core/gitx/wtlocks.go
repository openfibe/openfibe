package gitx

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// WorktreeLocks — реестр мьютексов команд git worktree по каноническому общему
// каталогу git: главный каталог, связанные рабочие копии, подкаталоги и симлинки
// одного репозитория получают один и тот же мьютекс.
type WorktreeLocks struct {
	mu sync.Mutex
	m  map[string]*sync.Mutex
}

// NewWorktreeLocks создаёт пустой реестр мьютексов git worktree.
func NewWorktreeLocks() *WorktreeLocks {
	return &WorktreeLocks{m: map[string]*sync.Mutex{}}
}

// For возвращает мьютекс репозитория, содержащего dir. Ключ — канонический общий
// каталог git: `git rev-parse --path-format=absolute --git-common-dir`, выполненный
// в dir, обрезанный по краям пробелов, пройденный через filepath.EvalSymlinks (при
// ошибке остаётся сырой путь) и filepath.Clean. Любой отказ git — *GitError.
func (l *WorktreeLocks) For(ctx context.Context, dir string) (*sync.Mutex, error) {
	res, err := Run(ctx, dir, ownEnv(), nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || res.ExitCode != 0 {
		if err == nil {
			err = fmt.Errorf("git exited with code %d", res.ExitCode)
		}
		return nil, hsErr("git rev-parse --git-common-dir", res, err)
	}
	p := strings.TrimSpace(string(res.Stdout))
	if resolved, eErr := filepath.EvalSymlinks(p); eErr == nil {
		p = resolved
	}
	key := filepath.Clean(p)
	l.mu.Lock()
	defer l.mu.Unlock()
	mu, ok := l.m[key]
	if !ok {
		mu = &sync.Mutex{}
		l.m[key] = mu
	}
	return mu, nil
}

// NewRepoShared создаёт обёртку над git-репозиторием в root, команды worktree
// которой сериализуются общим реестром locks; locks == nil ведёт себя как NewRepo.
func NewRepoShared(root string, locks *WorktreeLocks) *Repo {
	return &Repo{Root: root, locks: locks}
}

// LockWorktrees берёт тот же мьютекс команд worktree, что addWorktree и
// removeWorktree, и возвращает функцию разблокировки (многократный вызов
// безопасен: снимает блокировку один раз). Без реестра берётся собственный
// мьютекс Repo (как раньше); если реестр не смог разрешить ключ — ошибка,
// блокировка не берётся.
func (r *Repo) LockWorktrees(ctx context.Context) (unlock func(), err error) {
	var once sync.Once
	if r.locks != nil {
		mu, lErr := r.locks.For(ctx, r.Root)
		if lErr != nil {
			return nil, lErr
		}
		mu.Lock()
		return func() { once.Do(mu.Unlock) }, nil
	}
	r.wtMu.Lock()
	return func() { once.Do(r.wtMu.Unlock) }, nil
}
