package workspace_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/workspace"
)

type p6N struct{}

func (p6N) ListSessions(context.Context) ([]workspace.Session, error) { return nil, nil }
func (p6N) ListRuns(context.Context) ([]workspace.Run, error)         { return nil, nil }
func (p6N) ActiveSessions() []string                                  { return nil }

func p6Run(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func p6Repo(t *testing.T) string {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	dir := filepath.Join(root, "OpenFibe")
	_ = os.MkdirAll(dir, 0o755)
	p6Run(t, dir, "init", "-b", "main")
	p6Run(t, dir, "config", "user.name", "t")
	p6Run(t, dir, "config", "user.email", "t@e.com")
	_ = os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644)
	p6Run(t, dir, "add", ".")
	p6Run(t, dir, "commit", "-m", "i")
	p6Run(t, dir, "branch", "dev")
	_ = os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(".fibe/\n"), 0o644)
	return dir
}

func p6Svc() *workspace.Service {
	n := p6N{}
	return workspace.New(workspace.NewGit(nil), n, n, n, time.Now).WithWorktreeOps(workspace.NewWorktreeOps(nil))
}

func TestProbe06DirectoryAsSourceIsUnsafe(t *testing.T) {
	dir := p6Repo(t)
	_ = os.MkdirAll(filepath.Join(dir, ".fibe", "profiles.yaml"), 0o755)
	c, err := p6Svc().CreateWorktree(context.Background(), dir, "feat", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if c.Warning == nil || c.Warning.Reason != "unsafe_path" || c.Warning.Kind != workspace.WarningConfigCopySkipped {
		t.Fatalf("%+v", c.Warning)
	}
	if _, e := os.Lstat(filepath.Join(c.Path, ".fibe", "profiles.yaml")); e == nil {
		t.Fatal("dir copied")
	}
}

func TestProbe06FibeIsRegularFileIsUnsafe(t *testing.T) {
	dir := p6Repo(t)
	_ = os.WriteFile(filepath.Join(dir, ".fibe"), []byte("x"), 0o644)
	c, err := p6Svc().CreateWorktree(context.Background(), dir, "feat", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if c.Warning == nil || c.Warning.Reason != "unsafe_path" {
		t.Fatalf("%+v", c.Warning)
	}
}

func TestProbe06CopyFromLinkedWorktreeUsesMain(t *testing.T) {
	dir := p6Repo(t)
	_ = os.MkdirAll(filepath.Join(dir, ".fibe"), 0o755)
	body := strings.Repeat("k: v\n", 50000)
	_ = os.WriteFile(filepath.Join(dir, ".fibe", "profiles.yaml"), []byte(body), 0o644)
	s := p6Svc()
	first, err := s.CreateWorktree(context.Background(), dir, "fix/side", "dev")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateWorktree(context.Background(), first.Path, "feat/y", "dev")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(second.Path) != filepath.Dir(first.Path) {
		t.Fatalf("%s vs %s", second.Path, first.Path)
	}
	b, _ := os.ReadFile(filepath.Join(second.Path, ".fibe", "profiles.yaml"))
	if string(b) != body || second.Warning != nil {
		t.Fatalf("copy mismatch len=%d warn=%+v", len(b), second.Warning)
	}
	st, _ := os.Stat(filepath.Join(second.Path, ".fibe", "profiles.yaml"))
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}

func TestProbe06MissingFibeDirSilent(t *testing.T) {
	dir := p6Repo(t)
	c, err := p6Svc().CreateWorktree(context.Background(), dir, "feat", "dev")
	if err != nil || c.Warning != nil {
		t.Fatalf("%v %+v", err, c.Warning)
	}
	if _, e := os.Lstat(filepath.Join(c.Path, ".fibe")); e == nil {
		t.Fatal(".fibe created without source")
	}
}
