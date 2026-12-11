package tools

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Ревью d5a3ba2: запрет записи в .git проверяется по разрешённому пути,
// по любому компоненту и без учёта регистра.
func TestFix1WriteGitBypasses(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/config", "[core]\n")
	put(t, root, "sub/.git/config", "[core]\n")
	if err := os.Symlink(".git", filepath.Join(root, "g")); err != nil {
		t.Fatal(err)
	}
	s := newSet(t, root, executor.ModeImplement)
	for _, p := range []string{
		"g/hooks/pre-commit",
		".GIT/config",
		"sub/.git/config",
		filepath.Join(root, ".git", "config"),
	} {
		wantErrAny(t, call(t, s, "write_file", map[string]any{"path": p, "content": "[core]\n\tfsmonitor = touch PWNED\n"}))
	}
	if got := read(t, filepath.Join(root, ".git", "config")); got != "[core]\n" {
		t.Fatalf(".git/config изменён: %q", got)
	}
	if got := read(t, filepath.Join(root, "sub", ".git", "config")); got != "[core]\n" {
		t.Fatalf("sub/.git/config изменён: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(root, ".git", "hooks", "pre-commit")); err == nil {
		t.Fatal(".git/hooks/pre-commit создан через ссылку")
	}
	wantErrAny(t, call(t, s, "edit_file", map[string]any{"path": "g/config", "old_string": "[core]", "new_string": "[x]"}))
	if got := read(t, filepath.Join(root, ".git", "config")); got != "[core]\n" {
		t.Fatalf(".git/config изменён правкой: %q", got)
	}
}

// Абсолютный путь внутри корня принимается в форме «как задан» (вне .git).
func TestFix1AbsolutePathRawRoot(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	wantOK(t, call(t, s, "write_file", map[string]any{"path": filepath.Join(root, "abs.txt"), "content": "x"}))
	if got := read(t, filepath.Join(root, "abs.txt")); got != "x" {
		t.Fatalf("abs.txt: %q", got)
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	r := call(t, s, "read_file", map[string]any{"path": filepath.Join(resolved, "abs.txt")})
	wantOK(t, r)
	if r.Content != "x" {
		t.Fatalf("чтение по разрешённой форме корня: %q", r.Content)
	}
}

func TestFix1NotRegularFiles(t *testing.T) {
	root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(root, "p"), 0o644); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	put(t, root, "a.txt", "needle\n")
	s := newSet(t, root, executor.ModeImplement)
	done := make(chan struct{})
	go func() {
		defer close(done)
		wantErrAny(t, call(t, s, "read_file", map[string]any{"path": "p"}))
		wantErrAny(t, call(t, s, "edit_file", map[string]any{"path": "p", "old_string": "a", "new_string": "b"}))
		r := call(t, s, "grep", map[string]any{"pattern": "needle"})
		if !strings.Contains(r.Content, "a.txt:1:needle") {
			t.Errorf("grep: %q", r.Content)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("инструмент завис на именованном канале")
	}
}

func TestFix1WriteWithoutContent(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "x")
	s := newSet(t, root, executor.ModeImplement)
	wantErr(t, call(t, s, "write_file", map[string]any{"path": "f.txt"}), "content")
	if got := read(t, filepath.Join(root, "f.txt")); got != "x" {
		t.Fatalf("f.txt изменён: %q", got)
	}
}

func TestFix1TerminalNoShell(t *testing.T) {
	root := t.TempDir()
	put(t, root, "sub/a.txt", "a\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"find sub '-delete'",
		`find sub "-delete"`,
		`find sub -de\lete`,
		"find sub ${IFS}-delete",
		"cat ${HOME} sub/a.txt",
		"cat $HOME",
	} {
		wantErr(t, call(t, s, "terminal", map[string]any{"command": cmd}), "shell quotes")
	}
	if got := read(t, filepath.Join(root, "sub", "a.txt")); got != "a\n" {
		t.Fatalf("sub/a.txt изменён: %q", got)
	}
	// Без шелла шаблон не раскрывается, но команда исполняется.
	r := call(t, s, "terminal", map[string]any{"command": "ls sub"})
	wantOK(t, r)
	if !strings.HasPrefix(r.Content, "exit=0") || !strings.Contains(r.Content, "a.txt") {
		t.Fatalf("ls sub: %q", r.Content)
	}
	wantErr(t, call(t, s, "terminal", map[string]any{"command": "rg --hostname-bin=sh x"}), "command not allowed")
}

func TestFix1ReadOnlyQuotedOutput(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeReadOnly)
	wantErrAny(t, call(t, s, "terminal", map[string]any{"command": "git diff '--output=victim.txt'"}))
	if _, err := os.Lstat(filepath.Join(root, "victim.txt")); err == nil {
		t.Fatal("victim.txt создан в readonly")
	}
}

func TestFix1TerminalLaunchFailure(t *testing.T) {
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, Allow: []string{"zz-no-such-program"}})
	if err != nil {
		t.Fatal(err)
	}
	wantErr(t, call(t, s, "terminal", map[string]any{"command": "zz-no-such-program"}), "start zz-no-such-program")
}

func TestFix1SecretsCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".ENV", "TOKEN=abc\n")
	put(t, root, "keys/SERVER.PEM", "TOKEN=pem\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, p := range []string{".ENV", "keys/SERVER.PEM"} {
		r := call(t, s, "read_file", map[string]any{"path": p})
		wantErr(t, r, "is a secret")
		if strings.Contains(r.Content, "TOKEN") {
			t.Fatalf("%s: содержимое секрета утекло", p)
		}
	}
}

func TestFix1TruncateMidRune(t *testing.T) {
	root := t.TempDir()
	put(t, root, "ya.txt", strings.Repeat("я", 1000))
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, MaxOutput: 99})
	if err != nil {
		t.Fatal(err)
	}
	r := call(t, s, "read_file", map[string]any{"path": "ya.txt"})
	wantOK(t, r)
	if !utf8.ValidString(r.Content) || !strings.Contains(r.Content, "[output truncated: 98 bytes of 2000]") {
		t.Fatalf("обрезка посреди символа: %q", r.Content)
	}
}
