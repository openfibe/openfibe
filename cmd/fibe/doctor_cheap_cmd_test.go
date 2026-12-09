package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dccRepo готовит каталог репозитория с конфигом, где локальный профиль — на
// встроенном исполнителе, а стенд недоступен (закрытый порт), и PATH без claude.
func dccRepo(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("FIBE_JOURNAL", filepath.Join(t.TempDir(), "journal.db"))
	repo := t.TempDir()
	cfg := "default_local: stand\nprofiles:\n  stand:\n    kind: local_stand\n    executor: native\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:1\n"
	if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".fibe", "profiles.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	for _, b := range []string{"git", "go"} {
		if err := os.WriteFile(filepath.Join(bin, b), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return repo
}

// dccStdout подменяет os.Stdout на время fn и возвращает код и вывод.
func dccStdout(t *testing.T, fn func() int) (int, string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		data, _ := io.ReadAll(r)
		done <- string(data)
	}()
	code := fn()
	os.Stdout = old
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return code, out
}

// dccClaudeLine — строка проверки cli:claude в выводе doctor.
func dccClaudeLine(t *testing.T, out string) string {
	t.Helper()
	return dccLine(t, out, "cli:claude")
}

func dccLine(t *testing.T, out, name string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, name) {
			return line
		}
	}
	t.Fatalf("в выводе doctor нет строки %s:\n%s", name, out)
	return ""
}

func TestCmdDoctorCheapFlag(t *testing.T) {
	repo := dccRepo(t)
	_, out := dccStdout(t, func() int { return cmdDoctor([]string{"--cheap", "--repo", repo}) })
	line := dccClaudeLine(t, out)
	if !strings.HasPrefix(line, "[OK]") || !strings.Contains(line, "not needed") {
		t.Fatalf("fibe doctor --cheap: строка cli:claude должна быть [OK] … not needed: %q", line)
	}
}

func TestCmdDoctorWithoutCheapHintsFlag(t *testing.T) {
	repo := dccRepo(t)
	code, out := dccStdout(t, func() int { return cmdDoctor([]string{"--repo", repo}) })
	line := dccClaudeLine(t, out)
	if !strings.HasPrefix(line, "[FAIL]") || !strings.Contains(line, "fibe doctor --cheap") {
		t.Fatalf("fibe doctor без --cheap: строка cli:claude должна быть [FAIL] с подсказкой: %q", line)
	}
	if code != 1 {
		t.Fatalf("fibe doctor без claude: ожидали код 1, получили %d", code)
	}
}

func TestCmdDoctorCheapWithSandbox(t *testing.T) {
	repo := dccRepo(t)
	// Общий конфиг с песочницей; заглушка docker отвечает, что образа нет.
	cfgDir := filepath.Join(os.Getenv("HOME"), ".config", "fibe")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "profiles.yaml"), []byte("sandbox:\n  runtime: docker\n  image: golang:1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CACHE_HOME", filepath.Join(os.Getenv("HOME"), ".cache"))
	code, out := dccStdout(t, func() int { return cmdDoctor([]string{"--cheap", "--sandbox", "--repo", repo}) })
	if line := dccClaudeLine(t, out); !strings.HasPrefix(line, "[OK]") || !strings.Contains(line, "not needed") {
		t.Fatalf("--cheap --sandbox: строка cli:claude должна быть [OK] … not needed: %q", line)
	}
	if line := dccLine(t, out, "] sandbox "); !strings.HasPrefix(line, "[FAIL]") {
		t.Fatalf("--cheap --sandbox: проверка sandbox без образа должна быть [FAIL]: %q", line)
	}
	if code != 1 {
		t.Fatalf("ожидали код 1, получили %d", code)
	}
}

func TestCmdDoctorHelpNamesCheap(t *testing.T) {
	_, out := captureStderr(t, func() int { return cmdDoctor([]string{"-h"}) })
	if !strings.Contains(out, "-cheap") {
		t.Fatalf("справка fibe doctor не называет --cheap:\n%s", out)
	}
}
