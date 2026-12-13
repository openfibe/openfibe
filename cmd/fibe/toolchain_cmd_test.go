package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// cli-run «--pkgs в проекте не на Go»: ошибка, называющая --pkgs, до рабочих копий.
func TestCmdRunPkgsInRustProject(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "Cargo.toml"), []byte("[package]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FIBE_JOURNAL", filepath.Join(t.TempDir(), "j.db"))
	code, errOut := captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--prompt", "fix", "--pkgs", "./src", "--cheap"})
	})
	if code == 0 || !strings.Contains(errOut, "--pkgs") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe", "wt")); err == nil {
		t.Fatal("working copies were created")
	}
}

// cli-run «Подпроект не выбран» и неизвестный --project: ошибки до рабочих копий.
func TestCmdRunProjectFlag(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "t"}, {"config", "user.email", "t@t"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	for _, f := range []string{"frontend/package.json", "svc/api/go.mod"} {
		p := filepath.Join(repo, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "i"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FIBE_JOURNAL", filepath.Join(t.TempDir(), "j.db"))
	code, errOut := captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--prompt", "fix", "--cheap"})
	})
	if code == 0 || !strings.Contains(errOut, "--project") || !strings.Contains(errOut, "svc/api (go)") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	code, errOut = captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--prompt", "fix", "--cheap", "--project", "nope"})
	})
	if code == 0 || !strings.Contains(errOut, `"nope"`) {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(repo, ".fibe", "wt")); err == nil {
		t.Fatal("working copies were created")
	}
}
