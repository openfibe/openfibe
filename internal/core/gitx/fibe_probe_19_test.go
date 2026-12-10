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

// Зонд: хук из рабочей копии и core.hooksPath пользователя не исполняются
// при коммите через Run; stdin доходит до git.
func TestProbeRunIgnoresHooksAndPassesStdin(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "hook-ran")
	userHooks := filepath.Join(dir, "userhooks")
	global := filepath.Join(dir, "gitconfig")
	hook := "#!/bin/sh\ntouch " + marker + "\nexit 1\n"

	for _, p := range []string{filepath.Join(userHooks, "pre-commit"), filepath.Join(dir, "repo", ".git", "hooks", "pre-commit")} {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(hook), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(global, []byte("[core]\n\thooksPath = "+userHooks+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL="+global, "GIT_CONFIG_SYSTEM=/dev/null")
	repo := filepath.Join(dir, "repo")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, out)
	}
	// init мог пересоздать каталог hooks — положим хук ещё раз
	_ = os.MkdirAll(filepath.Join(repo, ".git", "hooks"), 0o755)
	_ = os.WriteFile(filepath.Join(repo, ".git", "hooks", "pre-commit"), []byte(hook), 0o755)
	_ = os.WriteFile(filepath.Join(repo, "f.txt"), []byte("x\n"), 0o644)

	ctx := context.Background()
	for _, args := range [][]string{{"add", "f.txt"}, {"-c", "user.name=t", "-c", "user.email=t@l", "commit", "-q", "-m", "m"}} {
		res, err := gitx.Run(ctx, repo, env, nil, args...)
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("git %v: err=%v exit=%d %s", args, err, res.ExitCode, res.Stderr)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("хук исполнен")
	}

	res, err := gitx.Run(ctx, repo, env, []byte("hello\n"), "hash-object", "--stdin")
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("hash-object: %v %s", err, res.Stderr)
	}
	// sha1 от "hello\n"
	if got := strings.TrimSpace(string(res.Stdout)); !strings.HasPrefix(got, "ce013625") {
		t.Errorf("stdin не передан, хеш %q", got)
	}
}
