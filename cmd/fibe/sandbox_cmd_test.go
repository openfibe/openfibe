package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// add-sandbox: флаг --sandbox (design §11).

// csbRepo готовит git-репозиторий и пустой домашний каталог: общего конфига нет,
// значит sandbox.image не задан. Журнал уводится во временный каталог.
func csbRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FIBE_JOURNAL", filepath.Join(t.TempDir(), "journal.db"))
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.name", "test"},
		{"config", "user.email", "test@local"},
		{"commit", "-q", "--allow-empty", "-m", "initial"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return repo
}

func csbNoFibeDir(t *testing.T, repo string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(repo, ".fibe")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("прогон не должен начинаться: каталог .fibe создан (stat: %v)", err)
	}
}

func csbWantImageError(t *testing.T, cmd string, code int, stderr string) {
	t.Helper()
	if code != 1 {
		t.Fatalf("%s --sandbox без образа — код 1, получили %d\n%s", cmd, code, stderr)
	}
	if !strings.Contains(stderr, "sandbox.image") {
		t.Fatalf("%s: сообщение должно называть sandbox.image:\n%s", cmd, stderr)
	}
}

func TestCmdRunSandboxWithoutImage(t *testing.T) {
	repo := csbRepo(t)
	code, stderr := captureStderr(t, func() int {
		return cmdRun([]string{"--sandbox", "--repo", repo, "--prompt", "задача"})
	})
	csbWantImageError(t, "fibe run", code, stderr)
	csbNoFibeDir(t, repo)
}

func TestCmdDoctorSandboxWithoutImage(t *testing.T) {
	repo := csbRepo(t)
	code, stderr := captureStderr(t, func() int {
		return cmdDoctor([]string{"--sandbox", "--repo", repo, "--gate", "true"})
	})
	csbWantImageError(t, "fibe doctor", code, stderr)
}

func TestCmdDoSandboxWithoutImage(t *testing.T) {
	repo := csbRepo(t)
	var out, errb bytes.Buffer
	code := cmdDo([]string{"--sandbox", "--repo", repo, "задача"}, &out, &errb)
	csbWantImageError(t, "fibe do", code, errb.String())
	csbNoFibeDir(t, repo)
}

func TestCmdBenchAcceptsSandboxFlag(t *testing.T) {
	csbRepo(t)
	var out, errb bytes.Buffer
	code := cmdBench([]string{"--sandbox"}, &out, &errb, benchDeps{})
	if code != 2 || !strings.Contains(errb.String(), "--tasks") {
		t.Fatalf("без --tasks и --repo — код 2 с подсказкой: код %d\n%s", code, errb.String())
	}
	if strings.Contains(errb.String(), "flag provided but not defined") {
		t.Fatalf("флаг --sandbox не принят:\n%s", errb.String())
	}
}
