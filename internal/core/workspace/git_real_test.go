package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// realGit выполняет git в каталоге dir через gitx.Run и падает при ошибке.
func realGit(t *testing.T, ctx context.Context, dir string, args ...string) {
	t.Helper()
	if _, err := gitx.Run(ctx, dir, nil, nil, args...); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
}

// evalp раскрывает ссылки в пути; тест сравнивает пути только после него.
func evalp(t *testing.T, p string) string {
	t.Helper()
	q, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatalf("eval symlinks %s: %v", p, err)
	}
	return q
}

// Реальный git: репозиторий с двумя ворктри, обзор через NewGit(nil),
// привязка сессии через симлинк и Inside вне репозитория.
func TestRealGitOverview(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	tmp := t.TempDir()
	realGit(t, ctx, tmp, "init", "-b", "main")
	realGit(t, ctx, tmp, "config", "user.name", "tester")
	realGit(t, ctx, tmp, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, tmp, "add", "a.txt")
	realGit(t, ctx, tmp, "commit", "-m", "init")
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, tmp, "worktree", "add", wt, "-b", "w")

	// Сессия с Repo через симлинк на ворктри принадлежит этому ворктри.
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(wt, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	git := NewGit(nil)
	inside, bare, top, err := git.Inside(ctx, tmp)
	if err != nil {
		t.Fatalf("inside: %v", err)
	}
	if !inside || bare {
		t.Errorf("inside=%v bare=%v, want true false", inside, bare)
	}
	if top != evalp(t, tmp) {
		t.Errorf("top = %q, want %q", top, evalp(t, tmp))
	}

	sessions := &fakeSessions{list: []Session{{ID: "s1", Repo: link, UpdatedAt: time.Now()}}}
	svc := New(git, sessions, &fakeRuns{}, fakeTurns{}, time.Now)
	ov, err := svc.Overview(ctx, wt)
	if err != nil {
		t.Fatalf("overview: %v", err)
	}
	if ov.Availability != "available" {
		t.Errorf("availability = %q, want available", ov.Availability)
	}
	if ov.Root != evalp(t, wt) {
		t.Errorf("root = %q, want %q", ov.Root, evalp(t, wt))
	}
	if len(ov.Worktrees) != 2 {
		t.Fatalf("want 2 worktrees, got %+v", ov.Worktrees)
	}
	first, second := ov.Worktrees[0], ov.Worktrees[1]
	if first.Path != evalp(t, wt) || !first.Current || first.Main {
		t.Errorf("worktrees[0] = %+v, want current wt %q", first, evalp(t, wt))
	}
	if first.Branch != "w" {
		t.Errorf("worktrees[0].Branch = %q, want w", first.Branch)
	}
	if !second.Main {
		t.Errorf("worktrees[1] = %+v, want main", second)
	}
	if second.Path != evalp(t, tmp) {
		t.Errorf("worktrees[1].Path = %q, want %q", second.Path, evalp(t, tmp))
	}
	if len(first.Sessions) != 1 || first.Sessions[0] != "s1" {
		t.Errorf("wt sessions = %v, want [s1] (repo reached through a symlink)", first.Sessions)
	}
	if first.Busy.Kind != "open" {
		t.Errorf("wt busy = %+v, want open", first.Busy)
	}
	if len(ov.Branches) != 2 || ov.Branches[0].Name != "main" || ov.Branches[1].Name != "w" {
		t.Fatalf("branches = %+v, want [main w]", ov.Branches)
	}
	bw := ov.Branches[1]
	if !bw.Current || bw.WorktreePath != "" {
		t.Errorf("branch w = %+v, want current", bw)
	}
	bmain := ov.Branches[0]
	if bmain.Current || bmain.WorktreePath != evalp(t, tmp) {
		t.Errorf("branch main = %+v, want worktree %q", bmain, evalp(t, tmp))
	}

	// Обычный каталог вне репозитория: inside=false без ошибки.
	plain := t.TempDir()
	inside, _, _, err = git.Inside(ctx, plain)
	if err != nil {
		t.Fatalf("inside outside git: %v", err)
	}
	if inside {
		t.Errorf("inside = true for %q, want false", plain)
	}
}
