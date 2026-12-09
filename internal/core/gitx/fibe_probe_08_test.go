package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func probe08Repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, a := range [][]string{{"init", "-q", "-b", "main"}, {"add", "a.txt"}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@local", "-c", "commit.gpgsign=false"}, a...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", a, err, out)
		}
	}
	return dir
}

// Неотслеживаемая висячая ссылка .fibe: сверять на диске нечего — не ошибка и не «отслеживается».
func TestProbeTracksFibeConfigDanglingLink(t *testing.T) {
	dir := probe08Repo(t)
	if err := os.Symlink("nowhere", filepath.Join(dir, ".fibe")); err != nil {
		t.Fatal(err)
	}
	got, err := gitx.NewRepo(dir).TracksFibeConfig(context.Background())
	if err != nil || got {
		t.Fatalf("TracksFibeConfig = %v, %v; ожидали false, nil", got, err)
	}
}
