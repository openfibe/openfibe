package codex

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Поиск программы (change codex-subscription, «Где искать codex»).

// putCodex кладёт в каталог приложений ChatGPT.app с исполняемым codex.
func putCodex(t *testing.T, apps, body string) string {
	t.Helper()
	path := filepath.Join(apps, appCodex)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// Сценарий «codex только в приложении ChatGPT»; первый каталог важнее второго.
func TestFindInApp(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	first, second := t.TempDir(), t.TempDir()
	want := putCodex(t, second, "")
	if got, err := find("", []string{first, second}); err != nil || got.path != want {
		t.Fatalf("find = %q, %v; ожидали %q", got.path, err, want)
	}
	want = putCodex(t, first, "")
	if got, err := find("", []string{first, second}); err != nil || got.path != want {
		t.Fatalf("find = %q, %v; ожидали %q", got.path, err, want)
	}
}

// Сценарий «codex в PATH и в приложении».
func TestFindPrefersPath(t *testing.T) {
	dir, apps := t.TempDir(), t.TempDir()
	want := filepath.Join(dir, "codex")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	putCodex(t, apps, "")
	got, err := find("", []string{apps})
	if err != nil || got.path != want {
		t.Fatalf("find = %q, %v; ожидали %q", got.path, err, want)
	}
	if got.login != "codex login" {
		t.Errorf("login = %q", got.login)
	}
}

// Сценарий «Заданная программа не найдена»: приложение её не заменяет.
func TestFindProgramIsExact(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	apps := t.TempDir()
	putCodex(t, apps, "")
	missing := filepath.Join(t.TempDir(), "codex")
	if got, err := find(missing, []string{apps}); err == nil || !strings.Contains(err.Error(), missing) {
		t.Fatalf("find = %q, %v; нужна ошибка с %q", got.path, err, missing)
	}
}

// Сценарий «Программа не установлена»; неисполняемый файл в приложении не годится.
func TestFindNothing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	apps := t.TempDir()
	if err := os.Chmod(putCodex(t, apps, ""), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := find("", []string{apps}); err == nil || !strings.Contains(err.Error(), "codex is not installed or not on PATH") {
		t.Fatalf("err = %v", err)
	}
}

// Сценарий «Вход с программой из приложения»: `codex login` в терминале не
// сработает, поэтому причина называет полный путь.
func TestStatusNamesAppPath(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	apps := t.TempDir()
	path := putCodex(t, apps, "echo 'Not logged in' >&2; exit 1")
	where, err := find("", []string{apps})
	if err != nil {
		t.Fatal(err)
	}
	if err := status(t.Context(), where); err == nil || !strings.Contains(err.Error(), path+" login") {
		t.Fatalf("err = %v; нужен путь %q", err, path)
	}
}
