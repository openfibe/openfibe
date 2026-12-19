package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// newCreateTestService — Service с реальными зависимостями и пустыми заглушками.
func newCreateTestService() *Service {
	return New(NewGit(nil), &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now).
		WithWorktreeOps(NewWorktreeOps(nil))
}

// initTestRepo инициализирует репозиторий с веткой main и одним коммитом.
func initTestRepo(t *testing.T, ctx context.Context, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	realGit(t, ctx, dir, "init", "-b", "main")
	realGit(t, ctx, dir, "config", "user.name", "tester")
	realGit(t, ctx, dir, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, dir, "add", "a.txt")
	realGit(t, ctx, dir, "commit", "-m", "init")
}

// commitFile записывает rel в dir и коммитит его в текущую ветку.
func commitFile(t *testing.T, ctx context.Context, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, dir, "add", rel)
	realGit(t, ctx, dir, "commit", "-m", "add "+rel)
}

// branchSHA — SHA коммита refs/heads/<name> в каталоге dir.
func branchSHA(t *testing.T, ctx context.Context, dir, name string) string {
	t.Helper()
	res, err := gitx.Run(ctx, dir, nil, nil, "rev-parse", "refs/heads/"+name)
	if err != nil {
		t.Fatalf("rev-parse %s: %v", name, err)
	}
	return strings.TrimSpace(string(res.Stdout))
}

// requireRefusal — отказ *Refusal заданного kind.
func requireRefusal(t *testing.T, err error, kind RefusalKind) *Refusal {
	t.Helper()
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("err = %v (%T), want *Refusal kind %s", err, err, kind)
	}
	if ref.Kind != kind {
		t.Fatalf("refusal kind = %s, want %s (err: %v)", ref.Kind, kind, err)
	}
	return ref
}

// gitAvailable пропускает тест, если git нельзя запустить.
func gitAvailable(t *testing.T) context.Context {
	t.Helper()
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	return context.Background()
}

// WorktreeDir — чистая функция: имя ветки с "/" становится каталогом через "-".
func TestWorktreeDirPure(t *testing.T) {
	if got := WorktreeDir("/home/u/dev/OpenFibe", "feature/payment"); got != "/home/u/dev/OpenFibe.worktrees/feature-payment" {
		t.Errorf("WorktreeDir = %q, want %q", got, "/home/u/dev/OpenFibe.worktrees/feature-payment")
	}
	if got := WorktreeDir("/home/u/dev/OpenFibe", "main"); got != "/home/u/dev/OpenFibe.worktrees/main" {
		t.Errorf("WorktreeDir = %q, want %q", got, "/home/u/dev/OpenFibe.worktrees/main")
	}
}

// Создание копии из основной: новая ветка стоит на коммите from и провернута.
func TestCreateWorktreeFromMain(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	realGit(t, ctx, repo, "branch", "dev")
	realGit(t, ctx, repo, "commit", "--allow-empty", "-m", "main moves on")

	svc := newCreateTestService()
	created, err := svc.CreateWorktree(ctx, repo, "feature/payment", "dev")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := WorktreeDir(evalp(t, repo), "feature/payment")
	if created.Path != want {
		t.Errorf("created path = %q, want %q", created.Path, want)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Errorf("worktree dir missing: %v", err)
	}
	if created.Warning != nil {
		t.Errorf("warning = %+v, want nil", created.Warning)
	}
	if branchSHA(t, ctx, repo, "feature/payment") != branchSHA(t, ctx, repo, "dev") {
		t.Errorf("new branch = %s, want the dev commit %s",
			branchSHA(t, ctx, repo, "feature/payment"), branchSHA(t, ctx, repo, "dev"))
	}
	res, err := gitx.Run(ctx, created.Path, nil, nil, "branch", "--show-current")
	if err != nil {
		t.Fatalf("branch --show-current: %v", err)
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != "feature/payment" {
		t.Errorf("checked out %q, want feature/payment", got)
	}
}

// Создание из связанной копии всё равно ложится под <main>.worktrees/.
func TestCreateWorktreeFromLinkedWorktree(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	realGit(t, ctx, repo, "branch", "dev")
	fix := WorktreeDir(evalp(t, repo), "fix-sidebar")
	realGit(t, ctx, repo, "worktree", "add", "-b", "fix-sidebar", fix, "refs/heads/dev")

	svc := newCreateTestService()
	created, err := svc.CreateWorktree(ctx, fix, "other", "dev")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	want := WorktreeDir(evalp(t, repo), "other")
	if created.Path != want {
		t.Errorf("created path = %q, want %q", created.Path, want)
	}
	if strings.HasPrefix(created.Path, fix+string(filepath.Separator)) {
		t.Errorf("created path %q is nested inside %q", created.Path, fix)
	}
	if _, err := os.Stat(created.Path); err != nil {
		t.Errorf("worktree dir missing: %v", err)
	}
}

// Каталоги назначения нет: dir_exists с Path и без новой ветки.
func TestCreateWorktreeDirExists(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	realGit(t, ctx, repo, "branch", "dev")
	target := WorktreeDir(evalp(t, repo), "feature/x")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}

	svc := newCreateTestService()
	_, err := svc.CreateWorktree(ctx, repo, "feature/x", "dev")
	ref := requireRefusal(t, err, RefusalDirExists)
	if ref.Path != target {
		t.Errorf("refusal path = %q, want %q", ref.Path, target)
	}
	res, err := gitx.Run(ctx, repo, nil, nil, "branch", "--list", "feature/x")
	if err != nil {
		t.Fatalf("branch --list: %v", err)
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != "" {
		t.Errorf("branch feature/x was created: %q", got)
	}
}

// Ветка уже существует: branch_exists.
func TestCreateWorktreeBranchExists(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	realGit(t, ctx, repo, "branch", "dev")

	svc := newCreateTestService()
	_, err := svc.CreateWorktree(ctx, repo, "dev", "main")
	requireRefusal(t, err, RefusalBranchExists)
}

// Некорректное имя ветки: invalid_branch_name.
func TestCreateWorktreeInvalidBranchName(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)

	svc := newCreateTestService()
	_, err := svc.CreateWorktree(ctx, repo, "-x", "main")
	requireRefusal(t, err, RefusalInvalidBranchName)
}

// Ветки from нет: branch_missing.
func TestCreateWorktreeBranchMissing(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)

	svc := newCreateTestService()
	_, err := svc.CreateWorktree(ctx, repo, "feature/x", "ghost")
	requireRefusal(t, err, RefusalBranchMissing)
}

// Без WorktreeOps вызов отказывает понятной ошибкой.
func TestCreateWorktreeWithoutWorktreeOps(t *testing.T) {
	ctx := context.Background()
	svc := New(NewGit(nil), &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
	_, err := svc.CreateWorktree(ctx, t.TempDir(), "feature/x", "main")
	if err == nil {
		t.Fatal("err = nil, want error about worktree operations")
	}
	if !strings.Contains(err.Error(), "worktree operations are not configured") {
		t.Errorf("err = %q, want message about worktree operations", err.Error())
	}
	var ref *Refusal
	if errors.As(err, &ref) {
		t.Errorf("err is *Refusal %+v, want a plain error", ref)
	}
}

// Необязаемый конфиг: безопасная копия с режимом 0600, остальное не копируется.
func TestCreateWorktreeCopiesUntrackedConfig(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	// .fibe/ вне индекса: git status копии не показывает его как untracked.
	if err := os.WriteFile(filepath.Join(repo, ".git", "info", "exclude"), []byte(".fibe/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, ".fibe", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".fibe", "profiles.yaml"), []byte("x: 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".fibe", "wt", "junk"), []byte("junk\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := newCreateTestService()
	created, err := svc.CreateWorktree(ctx, repo, "feature/cfg", "main")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if created.Warning != nil {
		t.Errorf("warning = %+v, want nil", created.Warning)
	}
	cfg := filepath.Join(created.Path, ".fibe", "profiles.yaml")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(data) != "x: 1" {
		t.Errorf("config content = %q, want %q", data, "x: 1")
	}
	fi, err := os.Stat(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("config mode = %o, want 600", fi.Mode().Perm())
	}
	if _, err := os.Lstat(filepath.Join(created.Path, ".fibe", "wt")); !os.IsNotExist(err) {
		t.Errorf(".fibe/wt in the new worktree: err = %v, want not exist", err)
	}
	res, err := gitx.Run(ctx, created.Path, nil, nil, "status", "--porcelain")
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if strings.Contains(string(res.Stdout), ".fibe") {
		t.Errorf("status lists .fibe:\n%s", res.Stdout)
	}
}

// Конфиг отслеживается в основной копии: git сам приносят версию ветки.
func TestCreateWorktreeTrackedConfigInMain(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	commitFile(t, ctx, repo, ".fibe/profiles.yaml", "main: 1")

	svc := newCreateTestService()
	created, err := svc.CreateWorktree(ctx, repo, "feature/t", "main")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(created.Path, ".fibe", "profiles.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(data) != "main: 1" {
		t.Errorf("config content = %q, want %q", data, "main: 1")
	}
	if created.Warning != nil {
		t.Errorf("warning = %+v, want nil", created.Warning)
	}
}

// Необязаем в main, но принадлежит from: в копию попадает версия from.
func TestCreateWorktreeConfigFromBranch(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "OpenFibe")
	initTestRepo(t, ctx, repo)
	if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".fibe", "profiles.yaml"), []byte("main: 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, repo, "checkout", "-b", "dev")
	commitFile(t, ctx, repo, ".fibe/profiles.yaml", "dev: 1")

	svc := newCreateTestService()
	created, err := svc.CreateWorktree(ctx, repo, "feature/b", "dev")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(created.Path, ".fibe", "profiles.yaml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if string(data) != "dev: 1" {
		t.Errorf("config content = %q, want %q", data, "dev: 1")
	}
	if created.Warning != nil {
		t.Errorf("warning = %+v, want nil", created.Warning)
	}
}

// Опасный источник: симлинк, висячий симлинк и симлинк .fibe — warning
// unsafe_path, но копия всё равно создана.
func TestCreateWorktreeUnsafeConfigSource(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, ctx context.Context, tmp, repo string)
	}{
		{"symlink file", func(t *testing.T, ctx context.Context, tmp, repo string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(repo, "a.txt"), filepath.Join(repo, ".fibe", "profiles.yaml")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}},
		{"dangling symlink", func(t *testing.T, ctx context.Context, tmp, repo string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(repo, "nope.yaml"), filepath.Join(repo, ".fibe", "profiles.yaml")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}},
		{"fibe dir symlink", func(t *testing.T, ctx context.Context, tmp, repo string) {
			t.Helper()
			outside := filepath.Join(tmp, "outside")
			if err := os.MkdirAll(filepath.Join(outside), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(outside, "profiles.yaml"), []byte("out: 1"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(repo, ".fibe")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := gitAvailable(t)
			tmp := t.TempDir()
			repo := filepath.Join(tmp, "OpenFibe")
			initTestRepo(t, ctx, repo)
			tc.setup(t, ctx, tmp, repo)

			svc := newCreateTestService()
			created, err := svc.CreateWorktree(ctx, repo, "feature/u", "main")
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if _, err := os.Stat(created.Path); err != nil {
				t.Errorf("worktree dir missing: %v", err)
			}
			w := created.Warning
			if w == nil {
				t.Fatalf("warning = nil, want config_copy_skipped with reason unsafe_path")
			}
			if w.Kind != WarningConfigCopySkipped {
				t.Errorf("warning kind = %q, want %q", w.Kind, WarningConfigCopySkipped)
			}
			if w.Reason != "unsafe_path" {
				t.Errorf("warning reason = %q, want unsafe_path", w.Reason)
			}
			if w.Path != filepath.Join(created.Path, ".fibe", "profiles.yaml") {
				t.Errorf("warning path = %q, want %q", w.Path, filepath.Join(created.Path, ".fibe", "profiles.yaml"))
			}
		})
	}
}
