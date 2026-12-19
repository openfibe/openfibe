package workspace

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Git — зависимости пакета от git: проверка каталога, состояние HEAD, ветки,
// рабочие копии, время регистрации копии и время коммита.
type Git interface {
	Inside(ctx context.Context, dir string) (inside bool, bare bool, top string, err error)
	HeadState(ctx context.Context, dir string) (gitx.HeadState, error)
	LocalBranches(ctx context.Context, dir string) ([]gitx.LocalBranch, error)
	Worktrees(ctx context.Context, dir string) ([]gitx.WorktreeEntry, error)
	RegisteredAt(ctx context.Context, dir string) (time.Time, bool, error)
	CommitTime(ctx context.Context, dir, rev string) (time.Time, error)
}

// Session — сессия проекта: каталог Repo и время последнего обновления.
type Session struct {
	ID, Repo  string
	UpdatedAt time.Time
}

// Run — прогон роя: SessionID, TaskID и состояние State.
type Run struct {
	ID        int64
	SessionID string
	TaskID    string
	State     string
}

// Sessions — список сессий.
type Sessions interface {
	ListSessions(ctx context.Context) ([]Session, error)
}

// Runs — список прогонов.
type Runs interface {
	ListRuns(ctx context.Context) ([]Run, error)
}

// ActiveTurns — сессии с текущим ходом агента.
type ActiveTurns interface {
	ActiveSessions() []string
}

// gitImpl — реализация Git поверх gitx; locks может быть nil.
type gitImpl struct {
	locks *gitx.WorktreeLocks
}

// NewGit создаёт Git поверх gitx с общим реестром мьютексов worktree.
func NewGit(locks *gitx.WorktreeLocks) Git {
	return &gitImpl{locks: locks}
}

func (g *gitImpl) repo(dir string) *gitx.Repo {
	return gitx.NewRepoShared(dir, g.locks)
}

// Inside: rev-parse с тремя флагами; каталог вне репозитория — inside=false
// без ошибки; голый репозиторный --show-toplevel отказывает, поэтому разбор
// мягкий: строки «false» и «true» означают голый репозиторий без корня.
func (g *gitImpl) Inside(ctx context.Context, dir string) (inside, bare bool, top string, err error) {
	res, runErr := gitx.Run(ctx, dir, nil, nil,
		"rev-parse", "--is-inside-work-tree", "--is-bare-repository", "--show-toplevel")
	stderr := string(res.Stderr)
	if runErr != nil && strings.Contains(stderr, "not a git repository") {
		return false, false, "", nil
	}
	lines := strings.Split(strings.TrimSpace(string(res.Stdout)), "\n")
	if len(lines) < 2 {
		return false, false, "", &gitx.GitError{Op: "rev-parse", Stderr: stderr, Err: fmt.Errorf("unexpected rev-parse output: %w", errOr(runErr))}
	}
	switch {
	case lines[0] == "false" && lines[1] == "true":
		// Голый репозиторий: корень рабочего дерева отсутствует.
		return true, true, "", nil
	case lines[0] == "true" && runErr == nil && len(lines) > 2:
		t := strings.TrimSpace(lines[2])
		if r, e := filepath.EvalSymlinks(t); e == nil {
			t = r
		}
		return true, false, filepath.Clean(t), nil
	}
	if runErr != nil {
		return false, false, "", &gitx.GitError{Op: "rev-parse", Stderr: stderr, Err: runErr}
	}
	return false, false, "", nil
}

// errOr подставляет ошибку или заглушку, когда ошибки нет.
func errOr(err error) error {
	if err == nil {
		return fmt.Errorf("git command failed")
	}
	return err
}

func (g *gitImpl) HeadState(ctx context.Context, dir string) (gitx.HeadState, error) {
	return g.repo(dir).HeadState(ctx)
}

func (g *gitImpl) LocalBranches(ctx context.Context, dir string) ([]gitx.LocalBranch, error) {
	return g.repo(dir).LocalBranches(ctx)
}

func (g *gitImpl) Worktrees(ctx context.Context, dir string) ([]gitx.WorktreeEntry, error) {
	return g.repo(dir).Worktrees(ctx)
}

func (g *gitImpl) RegisteredAt(ctx context.Context, dir string) (time.Time, bool, error) {
	return g.repo(dir).RegisteredAt(ctx)
}

// CommitTime: время последнего коммита rev в unix-секундах; rev после
// --end-of-options, поэтому опцией не становится.
func (g *gitImpl) CommitTime(ctx context.Context, dir, rev string) (time.Time, error) {
	res, err := gitx.Run(ctx, dir, nil, nil, "log", "-1", "--format=%ct", "--end-of-options", rev)
	if err != nil {
		return time.Time{}, fmt.Errorf("git log commit time: %w (%s)", err, strings.TrimSpace(string(res.Stderr)))
	}
	sec, pErr := strconv.ParseInt(strings.TrimSpace(string(res.Stdout)), 10, 64)
	if pErr != nil {
		return time.Time{}, fmt.Errorf("parse commit time: %w", pErr)
	}
	return time.Unix(sec, 0), nil
}
