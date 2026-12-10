package gitx_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func p22Git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@l"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
}

// Зонд: Run не исполняет хук из настроек репозитория, имя которого содержит «=» и точку.
func TestProbeRunSkipsConfigHookWithOddName(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "ran")
	p22Git(t, dir, "init", "-q")
	p22Git(t, dir, "config", "hook.x.y z=w.command", "touch "+marker)
	p22Git(t, dir, "config", "hook.x.y z=w.event", "pre-commit")
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := gitx.Run(context.Background(), dir, nil, nil, "add", "f"); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@l", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@l")
	if res, err := gitx.Run(context.Background(), dir, env, nil, "commit", "-qm", "m"); err != nil {
		t.Fatalf("commit: %v %s", err, res.Stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("хук из настроек исполнился")
	}
}

// Зонд: GIT_DIFF_OPTS вызывающего не влияет на diff, а срез env не меняется.
func TestProbeRunDropsDiffOptsAndKeepsCallerEnv(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	dir := t.TempDir()
	p22Git(t, dir, "init", "-q")
	body := strings.Repeat("line\n", 20)
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p22Git(t, dir, "add", "f")
	p22Git(t, dir, "commit", "-qm", "b")
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte(strings.Replace(body, "line", "LINE", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GIT_DIFF_OPTS=--bad-option-xyz", "GIT_LITERAL_PATHSPECS=1")
	orig := append([]string(nil), env...)
	res, err := gitx.Run(context.Background(), dir, env, nil, "diff")
	if err != nil {
		t.Fatalf("diff при GIT_DIFF_OPTS: %v %s", err, res.Stderr)
	}
	if !strings.Contains(string(res.Stdout), "+LINE") {
		t.Errorf("нет правки: %s", res.Stdout)
	}
	for i := range orig {
		if env[i] != orig[i] {
			t.Fatalf("срез вызывающего изменён на %d", i)
		}
	}
}
