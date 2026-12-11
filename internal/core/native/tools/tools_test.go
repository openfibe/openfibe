package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-native-tools: инструменты нативного агентного цикла.

func newSet(t *testing.T, root string, mode executor.Mode) *Set {
	t.Helper()
	s, err := New(Options{Root: root, Mode: mode})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func call(t *testing.T, s *Set, name string, in any) Result {
	t.Helper()
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	return s.Exec(context.Background(), name, data)
}

func put(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantErr(t *testing.T, r Result, sub string) {
	t.Helper()
	if !r.IsError || !strings.Contains(r.Content, sub) {
		t.Fatalf("ожидали ошибку инструмента с %q, получили %+v", sub, r)
	}
}

func wantOK(t *testing.T, r Result) {
	t.Helper()
	if r.IsError {
		t.Fatalf("ожидали успех, получили ошибку: %s", r.Content)
	}
}

func TestSpecsOrderAndSchemas(t *testing.T) {
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	var names []string
	for _, sp := range s.Specs() {
		names = append(names, sp.Name)
		if sp.Description == "" {
			t.Errorf("%s: пустое описание", sp.Name)
		}
		var schema map[string]any
		if err := json.Unmarshal(sp.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Errorf("%s: схема входа должна быть JSON object: %s", sp.Name, sp.InputSchema)
		}
	}
	want := "read_file,write_file,edit_file,grep,glob,terminal,attempt_completion"
	if strings.Join(names, ",") != want {
		t.Fatalf("порядок инструментов: %v", names)
	}
}

func TestUnknownToolAndBadInput(t *testing.T) {
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	wantErr(t, s.Exec(context.Background(), "rm_rf", json.RawMessage(`{}`)), "unknown tool")
	wantErr(t, s.Exec(context.Background(), "read_file", json.RawMessage(`{"path": 5}`)), "read_file")
}

func TestNewRejectsMissingRoot(t *testing.T) {
	if _, err := New(Options{Root: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Fatal("несуществующий корень — ошибка New")
	}
}

func TestPathsStayInsideRoot(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	outside := filepath.Join(base, "outside")
	put(t, outside, "secret.txt", "TOP-SECRET")
	put(t, root, "in.txt", "ok")
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	s := newSet(t, root, executor.ModeImplement)
	for _, p := range []string{"../outside/secret.txt", filepath.Join(outside, "secret.txt"), "link/secret.txt"} {
		r := call(t, s, "read_file", map[string]any{"path": p})
		wantErr(t, r, "outside the working copy")
		if strings.Contains(r.Content, "TOP-SECRET") {
			t.Fatalf("%s: содержимое файла вне корня утекло", p)
		}
	}
	wantErr(t, call(t, s, "write_file", map[string]any{"path": "link/new.txt", "content": "x"}), "outside the working copy")
	if _, err := os.Stat(filepath.Join(outside, "new.txt")); err == nil {
		t.Fatal("запись через ссылку наружу создала файл вне корня")
	}
	r := call(t, s, "read_file", map[string]any{"path": filepath.Join(root, "in.txt")})
	wantOK(t, r)
	if r.Content != "ok" {
		t.Fatalf("абсолютный путь внутри корня: %q", r.Content)
	}
}

func TestWriteRejectsGitAndSymlink(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/hooks/README", "x")
	put(t, root, "real.go", "package real\n")
	if err := os.Symlink("real.go", filepath.Join(root, "alias.go")); err != nil {
		t.Fatal(err)
	}
	s := newSet(t, root, executor.ModeImplement)
	wantErrAny(t, call(t, s, "write_file", map[string]any{"path": ".git/hooks/pre-commit", "content": "#!/bin/sh\n"}))
	if _, err := os.Stat(filepath.Join(root, ".git/hooks/pre-commit")); err == nil {
		t.Fatal("запись в .git прошла")
	}
	wantErrAny(t, call(t, s, "write_file", map[string]any{"path": "alias.go", "content": "package x\n"}))
	wantErrAny(t, call(t, s, "edit_file", map[string]any{"path": "alias.go", "old_string": "real", "new_string": "x"}))
	if got := read(t, filepath.Join(root, "real.go")); got != "package real\n" {
		t.Fatalf("цель ссылки изменилась: %q", got)
	}
}

func wantErrAny(t *testing.T, r Result) {
	t.Helper()
	if !r.IsError {
		t.Fatalf("ожидали ошибку инструмента, получили %+v", r)
	}
}

func TestReadRangeAndWriteNewDir(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "a\nb\nc\nd\n")
	s := newSet(t, root, executor.ModeImplement)
	r := call(t, s, "read_file", map[string]any{"path": "f.txt", "offset": 2, "limit": 2})
	wantOK(t, r)
	if r.Content != "b\nc\n" {
		t.Fatalf("диапазон строк: %q", r.Content)
	}
	r = call(t, s, "write_file", map[string]any{"path": "pkg/sub/x.go", "content": "package sub\n"})
	wantOK(t, r)
	if got := read(t, filepath.Join(root, "pkg/sub/x.go")); got != "package sub\n" {
		t.Fatalf("содержимое: %q", got)
	}
	if !strings.Contains(r.Content, "pkg/sub/x.go") || !strings.Contains(r.Content, "12") {
		t.Fatalf("результат записи должен называть путь и число байт: %q", r.Content)
	}
	wantErrAny(t, call(t, s, "read_file", map[string]any{"path": "nope.txt"}))
	wantErrAny(t, call(t, s, "read_file", map[string]any{"path": "pkg"}))
	r = call(t, s, "read_file", map[string]any{"path": "f.txt", "offset": 10})
	wantOK(t, r)
	if r.Content != "" {
		t.Fatalf("offset за концом файла — пустой результат: %q", r.Content)
	}
}

func TestWriteThroughInnerDirLink(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "real"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real", filepath.Join(root, "dirlink")); err != nil {
		t.Fatal(err)
	}
	s := newSet(t, root, executor.ModeImplement)
	wantOK(t, call(t, s, "write_file", map[string]any{"path": "dirlink/n.go", "content": "package real\n"}))
	if got := read(t, filepath.Join(root, "real", "n.go")); got != "package real\n" {
		t.Fatalf("новый файл в каталоге-ссылке внутрь корня: %q", got)
	}
}

func TestSecretsHidden(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	put(t, root, "cfg/.env.local", "TOKEN=def\n")
	put(t, root, "keys/server.pem", "TOKEN=pem\n")
	put(t, root, "keys/id_ed25519", "TOKEN=ssh\n")
	put(t, root, "app.go", "package app\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, p := range []string{".env", "cfg/.env.local", "keys/server.pem", "keys/id_ed25519"} {
		r := call(t, s, "read_file", map[string]any{"path": p})
		wantErr(t, r, "is a secret")
		if strings.Contains(r.Content, "TOKEN") {
			t.Fatalf("%s: содержимое секрета утекло", p)
		}
	}
	if r := call(t, s, "grep", map[string]any{"pattern": "TOKEN"}); !strings.Contains(r.Content, "no matches") {
		t.Fatalf("grep не должен читать секреты: %q", r.Content)
	}
	if r := call(t, s, "glob", map[string]any{"pattern": "**/.env*"}); !strings.Contains(r.Content, "no files") {
		t.Fatalf("glob не должен показывать секреты: %q", r.Content)
	}
}

func TestEditFile(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	p := filepath.Join(root, "e.go")

	put(t, root, "e.go", "a\nx := 1\nb\n")
	wantOK(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "x := 1", "new_string": "x := 2"}))
	if got := read(t, p); got != "a\nx := 2\nb\n" {
		t.Fatalf("точная замена: %q", got)
	}

	put(t, root, "e.go", "return nil\nreturn nil\n")
	wantErr(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "return nil", "new_string": "return err"}), "ambiguous")
	if got := read(t, p); got != "return nil\nreturn nil\n" {
		t.Fatalf("неоднозначная правка изменила файл: %q", got)
	}
	wantOK(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "return nil", "new_string": "return err", "replace_all": true}))
	if got := read(t, p); got != "return err\nreturn err\n" {
		t.Fatalf("replace_all: %q", got)
	}

	put(t, root, "e.go", "func f() {\n\tif x {\n\t\treturn 1\n\t}\n\treturn 0\n}\n")
	wantOK(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "if x {\n    return 1\n}", "new_string": "\tif y {\n\t\treturn 2\n\t}"}))
	if got := read(t, p); got != "func f() {\n\tif y {\n\t\treturn 2\n\t}\n\treturn 0\n}\n" {
		t.Fatalf("нечёткая замена по отступам: %q", got)
	}

	wantErr(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "nothing here", "new_string": "x"}), "not found")

	put(t, root, "e.go", "\tfoo()\n\tbar()\n\t  foo()\n\tbar()\n")
	wantErr(t, call(t, s, "edit_file", map[string]any{"path": "e.go", "old_string": "foo()\nbar()", "new_string": "baz()"}), "ambiguous")
}

func TestGrep(t *testing.T) {
	root := t.TempDir()
	put(t, root, "b.go", "package b\n\nfunc Foo() {}\n")
	put(t, root, "a.go", "// Foo\n")
	put(t, root, ".git/config", "Foo\n")
	put(t, root, "bin.dat", "Foo\x00\x01")
	put(t, root, "sub/c.txt", "Foo here\n")
	s := newSet(t, root, executor.ModeImplement)
	r := call(t, s, "grep", map[string]any{"pattern": "Foo"})
	wantOK(t, r)
	if strings.TrimRight(r.Content, "\n") != "a.go:1:// Foo\nb.go:3:func Foo() {}\nsub/c.txt:1:Foo here" {
		t.Fatalf("grep: %q", r.Content)
	}
	r = call(t, s, "grep", map[string]any{"pattern": "Foo", "glob": "*.go"})
	if strings.TrimRight(r.Content, "\n") != "a.go:1:// Foo\nb.go:3:func Foo() {}" {
		t.Fatalf("grep с glob: %q", r.Content)
	}
	r = call(t, s, "grep", map[string]any{"pattern": "Foo", "path": "sub"})
	if strings.TrimRight(r.Content, "\n") != "sub/c.txt:1:Foo here" {
		t.Fatalf("grep с path: %q", r.Content)
	}
	r = call(t, s, "grep", map[string]any{"pattern": "Nothing"})
	wantOK(t, r)
	if !strings.Contains(r.Content, "no matches") {
		t.Fatalf("нет совпадений: %q", r.Content)
	}
	wantErrAny(t, call(t, s, "grep", map[string]any{"pattern": "("}))
}

func TestGlob(t *testing.T) {
	root := t.TempDir()
	put(t, root, "x_test.go", "")
	put(t, root, "pkg/a/y_test.go", "")
	put(t, root, "pkg/a/y.go", "")
	put(t, root, ".git/z_test.go", "")
	s := newSet(t, root, executor.ModeImplement)
	r := call(t, s, "glob", map[string]any{"pattern": "**/*_test.go"})
	wantOK(t, r)
	if strings.TrimRight(r.Content, "\n") != "pkg/a/y_test.go\nx_test.go" {
		t.Fatalf("glob: %q", r.Content)
	}
	r = call(t, s, "glob", map[string]any{"pattern": "pkg/*/*.go"})
	if strings.TrimRight(r.Content, "\n") != "pkg/a/y.go\npkg/a/y_test.go" {
		t.Fatalf("glob без **: %q", r.Content)
	}
	if r := call(t, s, "glob", map[string]any{"pattern": "*.rs"}); !strings.Contains(r.Content, "no files") {
		t.Fatalf("нет файлов: %q", r.Content)
	}
}

func TestTerminalAllowed(t *testing.T) {
	root := t.TempDir()
	s := newSet(t, root, executor.ModeImplement)
	r := call(t, s, "terminal", map[string]any{"command": "go version"})
	wantOK(t, r)
	if !strings.HasPrefix(r.Content, "exit=0") || !strings.Contains(r.Content, "go version") {
		t.Fatalf("go version: %q", r.Content)
	}
	put(t, root, "f.txt", "hello\n")
	r = call(t, s, "terminal", map[string]any{"command": "cat f.txt nope.txt"})
	wantOK(t, r)
	if !strings.HasPrefix(r.Content, "exit=1") || !strings.Contains(r.Content, "hello") {
		t.Fatalf("ненулевой код — не ошибка инструмента, вывод объединён: %q", r.Content)
	}
}

func TestTerminalRejects(t *testing.T) {
	root := t.TempDir()
	put(t, root, "pkg/a.go", "package pkg\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"git commit -m x", "rm -rf pkg", "find . -delete", "find . -exec rm {} +",
		"go vet ./... ; rm -rf pkg", "ls && rm -rf pkg", "ls | sh", "cat $(echo pkg/a.go)",
		"ls > pkg/a.go", "echo `rm -rf pkg`", "ls\nrm -rf pkg", "rg --pre=sh x", "git diff --output=pkg/a.go",
		"git -c core.pager=sh log",
	} {
		r := call(t, s, "terminal", map[string]any{"command": cmd})
		if !r.IsError {
			t.Errorf("%q: ожидали отказ, получили %q", cmd, r.Content)
		}
	}
	if got := read(t, filepath.Join(root, "pkg/a.go")); got != "package pkg\n" {
		t.Fatalf("файл изменён отклонённой командой: %q", got)
	}
	wantErr(t, call(t, s, "terminal", map[string]any{"command": "rm -rf pkg"}), "command not allowed")
	wantErr(t, call(t, s, "terminal", map[string]any{"command": "ls ; ls"}), "command composition")
	wantErr(t, call(t, s, "terminal", map[string]any{"command": "ls > pkg/a.go"}), "command composition")
	for _, cmd := range []string{"find . -delete", "find . -exec rm {} +", "rg --pre=sh x", "git diff --output=pkg/a.go"} {
		wantErr(t, call(t, s, "terminal", map[string]any{"command": cmd}), "command not allowed")
	}
}

func TestTerminalTimeout(t *testing.T) {
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, TerminalTimeout: time.Second, Allow: []string{"sleep"}})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := call(t, s, "terminal", map[string]any{"command": "sleep 30"})
	if time.Since(start) > 10*time.Second {
		t.Fatalf("срок не соблюдён: %s", time.Since(start))
	}
	wantErr(t, r, "timed out")
}

func TestTerminalCanceled(t *testing.T) {
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, Allow: []string{"sleep"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	start := time.Now()
	r := s.Exec(ctx, "terminal", json.RawMessage(`{"command":"sleep 30"}`))
	if time.Since(start) > 10*time.Second {
		t.Fatalf("отмена не прервала команду: %s", time.Since(start))
	}
	wantErrAny(t, r)
}

func TestReadOnlyMode(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "x\n")
	s := newSet(t, root, executor.ModeReadOnly)
	for _, sp := range s.Specs() {
		if sp.Name == "write_file" || sp.Name == "edit_file" {
			t.Fatalf("в readonly нет %s", sp.Name)
		}
	}
	wantErrAny(t, call(t, s, "write_file", map[string]any{"path": "new.txt", "content": "x"}))
	wantErrAny(t, call(t, s, "edit_file", map[string]any{"path": "f.txt", "old_string": "x", "new_string": "y"}))
	wantErrAny(t, call(t, s, "terminal", map[string]any{"command": "go test ./..."}))
	if _, err := os.Stat(filepath.Join(root, "new.txt")); err == nil {
		t.Fatal("запись в readonly прошла")
	}
	wantErrAny(t, call(t, s, "terminal", map[string]any{"command": "head f.txt"}))
	wantOK(t, call(t, s, "terminal", map[string]any{"command": "cat f.txt"}))
}

func TestAttemptCompletion(t *testing.T) {
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	r := call(t, s, "attempt_completion", map[string]any{"result": "готово"})
	if !r.Done || r.IsError || r.Content != "готово" {
		t.Fatalf("attempt_completion: %+v", r)
	}
	if r := call(t, s, "read_file", map[string]any{"path": "nope"}); r.Done {
		t.Fatal("Done только у attempt_completion")
	}
}

func TestOutputTruncatedOnRuneBoundary(t *testing.T) {
	root := t.TempDir()
	put(t, root, "ya.txt", strings.Repeat("я", 1000))
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, MaxOutput: 100})
	if err != nil {
		t.Fatal(err)
	}
	r := call(t, s, "read_file", map[string]any{"path": "ya.txt"})
	wantOK(t, r)
	i := strings.Index(r.Content, "\n[output truncated: ")
	if i < 0 || i > 100 {
		t.Fatalf("обрезка: строка обрезки на позиции %d: %q", i, r.Content)
	}
	if !utf8.ValidString(r.Content) || !strings.Contains(r.Content, "of 2000]") {
		t.Fatalf("обрезка по границе руны и счёт байт: %q", r.Content)
	}
}
