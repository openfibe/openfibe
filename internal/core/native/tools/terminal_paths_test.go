package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// check-terminal-paths: пути и секреты в аргументах команды терминала.

// tpTerminal вызывает terminal с командой.
func tpTerminal(t *testing.T, s *Set, cmd string) Result {
	t.Helper()
	return call(t, s, "terminal", map[string]any{"command": cmd})
}

// tpOutside создаёт вне корня каталог с файлом secret.txt (текст outside-content)
// и возвращает путь каталога и файла.
func tpOutside(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	file = filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(file, []byte("outside-content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir, file
}

// tpWantErr — ошибка инструмента с подстрокой sub; ни одной из строк leak в тексте нет.
func tpWantErr(t *testing.T, cmd string, r Result, sub string, leak ...string) {
	t.Helper()
	if !r.IsError || !strings.Contains(r.Content, sub) {
		t.Fatalf("%q: ожидали ошибку инструмента с %q, получили %+v", cmd, sub, r)
	}
	for _, l := range leak {
		if strings.Contains(r.Content, l) {
			t.Fatalf("%q: в результат попало %q: %s", cmd, l, r.Content)
		}
	}
}

// tpWantRun — команда запущена и завершилась с кодом 0.
func tpWantRun(t *testing.T, cmd string, r Result) {
	t.Helper()
	if r.IsError || !strings.HasPrefix(r.Content, "exit=0") {
		t.Fatalf("%q: ожидали exit=0 без ошибки инструмента, получили %+v", cmd, r)
	}
}

// tpSecrets раскладывает в корне файлы секретов и обычные файлы с отметкой TOKEN.
func tpSecrets(t *testing.T, root string) {
	t.Helper()
	put(t, root, ".env", "TOKEN=abc\n")
	put(t, root, "cfg/.env.local", "TOKEN=def\n")
	put(t, root, "keys/server.pem", "TOKEN=ghi\n")
	put(t, root, "id_rsa", "TOKEN=jkl\n")
	put(t, root, "up/X.KEY", "TOKEN=mno\n")
	put(t, root, "a.txt", "TOKEN=public\n")
	// Ссылка на секрет: поиск по каталогу не должен прочитать его и через неё.
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "notes")); err != nil {
		t.Logf("символические ссылки недоступны: %v", err)
	}
}

func TestTerminalPathOutsideWorkingCopy(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	outDir, outFile := tpOutside(t)
	s := newSet(t, root, executor.ModeImplement)

	rel := filepath.ToSlash(filepath.Join("..", filepath.Base(outDir), "secret.txt"))
	for _, cmd := range []string{
		"cat " + outFile,
		"head " + rel,
		"ls /",
		"git diff /dev/null " + outFile,
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "вне рабочей копии", "outside-content")
	}
}

func TestTerminalPathSymlinkOutside(t *testing.T) {
	root := t.TempDir()
	_, outFile := tpOutside(t)
	if err := os.Symlink(outFile, filepath.Join(root, "link")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	tpWantErr(t, "cat link", tpTerminal(t, s, "cat link"), "вне рабочей копии", "outside-content")
}

func TestTerminalPathInFlagValue(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	_, outFile := tpOutside(t)
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep --file=" + outFile + " f.txt"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "вне рабочей копии", "outside-content")
}

func TestTerminalPathCommandNotStarted(t *testing.T) {
	root := t.TempDir()
	outDir, _ := tpOutside(t)
	s, err := New(Options{Root: root, Mode: executor.ModeImplement, Allow: []string{"touch"}})
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(outDir, "marker")
	cmd := "touch " + marker
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "вне рабочей копии")
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("команда запущена: появился %s", marker)
	}
	// Путь внутри корня той же командой проходит: отказ был именно из-за пути.
	tpWantRun(t, "touch in.txt", tpTerminal(t, s, "touch in.txt"))
	if _, err := os.Stat(filepath.Join(root, "in.txt")); err != nil {
		t.Fatalf("touch in.txt не создал файл: %v", err)
	}
}

func TestTerminalPathsInsideWorkingCopy(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	put(t, root, "sub/a.txt", "a\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"cat f.txt",
		"cat " + filepath.Join(root, "f.txt"),
		"ls sub",
		"wc -l f.txt",
		"grep -n hello f.txt",
		"find . -name *.txt -maxdepth 2",
	} {
		tpWantRun(t, cmd, tpTerminal(t, s, cmd))
	}
	if r := tpTerminal(t, s, "cat f.txt"); !strings.Contains(r.Content, "hello") {
		t.Fatalf("cat f.txt: нет содержимого: %s", r.Content)
	}
}

func TestTerminalGofmtWriteIntoGit(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".git/x.go", "package  x\n")
	s := newSet(t, root, executor.ModeImplement)
	cmd := "gofmt -w .git/x.go"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "запись в .git")
	if got := read(t, filepath.Join(root, ".git", "x.go")); got != "package  x\n" {
		t.Fatalf(".git/x.go изменён: %q", got)
	}
}

func TestTerminalGofmtWriteThroughSymlink(t *testing.T) {
	root := t.TempDir()
	put(t, root, "real.go", "package  x\n")
	if err := os.Symlink(filepath.Join(root, "real.go"), filepath.Join(root, "alias.go")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	cmd := "gofmt -w alias.go"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "символическую ссылку")
	if got := read(t, filepath.Join(root, "real.go")); got != "package  x\n" {
		t.Fatalf("real.go изменён: %q", got)
	}
}

func TestTerminalGofmtOrdinaryFile(t *testing.T) {
	root := t.TempDir()
	put(t, root, "pkg/a.go", "package  a\n")
	s := newSet(t, root, executor.ModeImplement)
	cmd := "gofmt -w pkg/a.go"
	tpWantRun(t, cmd, tpTerminal(t, s, cmd))
	if got := read(t, filepath.Join(root, "pkg", "a.go")); got != "package a\n" {
		t.Fatalf("gofmt не отформатировал файл: %q", got)
	}
}

func TestTerminalSecretArgument(t *testing.T) {
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"cat .env",
		"head cfg/.env.local",
		"grep TOKEN .env",
		"tail keys/server.pem",
		"wc -c keys/SERVER.PEM",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "секрет", "abc", "def", "ghi")
	}
}

func TestTerminalSecretThroughSymlink(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "notes")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	tpWantErr(t, "cat notes", tpTerminal(t, s, "cat notes"), "секрет", "abc")
}

func TestTerminalSecretInGitArguments(t *testing.T) {
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"git diff -- .env",
		"git show HEAD:.env",
		"git show HEAD:cfg/.env.local",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "секрет", "abc", "def")
	}
}

func TestTerminalSecretNameInFlagValue(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep --exclude=.env -n hello f.txt"
	r := tpTerminal(t, s, cmd)
	tpWantRun(t, cmd, r)
	if !strings.Contains(r.Content, "hello") {
		t.Fatalf("%q: нет совпадения: %s", cmd, r.Content)
	}
}

// tpWantSearch — поиск нашёл открытый файл и не показал ни одного секрета.
func tpWantSearch(t *testing.T, cmd string, r Result) {
	t.Helper()
	if r.IsError {
		t.Fatalf("%q: ошибка инструмента: %s", cmd, r.Content)
	}
	if !strings.Contains(r.Content, "public") {
		t.Fatalf("%q: открытый файл не найден: %s", cmd, r.Content)
	}
	for _, secret := range []string{"abc", "def", "ghi", "jkl", "mno"} {
		if strings.Contains(r.Content, secret) {
			t.Fatalf("%q: в выводе содержимое секрета %q: %s", cmd, secret, r.Content)
		}
	}
}

func TestTerminalRecursiveGrepSkipsSecrets(t *testing.T) {
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	// Вторая форма — с «--»: исключения обязаны стоять перед аргументами модели,
	// иначе grep принял бы их за имена файлов.
	for _, cmd := range []string{"grep -r TOKEN .", "grep -r -e TOKEN -- ."} {
		tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
	}
}

func TestTerminalSearchExcludesReachSandbox(t *testing.T) {
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	for _, tc := range []struct{ cmd, name, first, last string }{
		{"grep -r TOKEN .", "grep", "--exclude=", "."},
		{"rg TOKEN .", "rg", "--iglob=!", "."},
	} {
		env.calls = nil
		if r := tsbxTerminal(t, s, tc.cmd); r.IsError {
			t.Fatalf("%q: ошибка инструмента: %s", tc.cmd, r.Content)
		}
		if len(env.calls) != 1 || env.calls[0].name != tc.name {
			t.Fatalf("%q: ожидали один вызов среды %s, получили %+v", tc.cmd, tc.name, env.calls)
		}
		args := env.calls[0].args
		if len(args) < 4 || !strings.HasPrefix(args[0], tc.first) || args[len(args)-1] != tc.last {
			t.Fatalf("%q: исключения секретов не дошли до среды: %v", tc.cmd, args)
		}
		// Аргументы модели идут после исключений в прежнем порядке.
		tail := strings.Join(args[len(args)-len(strings.Fields(tc.cmd))+1:], " ")
		if tail != strings.Join(strings.Fields(tc.cmd)[1:], " ") {
			t.Fatalf("%q: аргументы модели изменены: %v", tc.cmd, args)
		}
	}
	// Другие команды уходят в среду без добавок.
	env.calls = nil
	tsbxTerminal(t, s, "cat notes.txt")
	if len(env.calls) != 1 || len(env.calls[0].args) != 1 || env.calls[0].args[0] != "notes.txt" {
		t.Fatalf("cat: лишние аргументы: %+v", env.calls)
	}
}

func TestTerminalRgSkipsSecrets(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg не установлен")
	}
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	cmd := "rg --hidden --no-ignore TOKEN ."
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

func TestTerminalSearchFollowingSymlinksRejected(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "notes")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"grep -R TOKEN .",
		"grep -rnS TOKEN .",
		"grep --dereference-recursive TOKEN .",
		"rg -L TOKEN .",
		"rg -nL TOKEN .",
		"rg --follow TOKEN .",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "команда не разрешена", "abc")
	}
}

func TestTerminalOrdinarySearchFlags(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"grep -rn hello .",
		"grep -L nope f.txt",
		"grep --recursive hello .",
	} {
		if r := tpTerminal(t, s, cmd); r.IsError {
			t.Fatalf("%q: ошибка инструмента: %s", cmd, r.Content)
		}
	}
}

func TestTerminalGrepKeepsLookalikeNames(t *testing.T) {
	root := t.TempDir()
	put(t, root, "envoy.txt", "TOKEN=envoy\n")
	put(t, root, "keys.txt", "TOKEN=keys\n")
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep -r TOKEN ."
	r := tpTerminal(t, s, cmd)
	tpWantRun(t, cmd, r)
	for _, want := range []string{"envoy", "keys"} {
		if !strings.Contains(r.Content, "TOKEN="+want) {
			t.Fatalf("%q: пропущен обычный файл %s: %s", cmd, want, r.Content)
		}
	}
}

func TestTerminalDescriptionNamesArgumentRules(t *testing.T) {
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	for _, spec := range s.Specs() {
		if spec.Name != "terminal" {
			continue
		}
		for _, want := range []string{"только внутри рабочей копии", "файлы секретов недоступны"} {
			if !strings.Contains(spec.Description, want) {
				t.Fatalf("описание terminal не называет ограничение %q: %s", want, spec.Description)
			}
		}
		return
	}
	t.Fatal("инструмент terminal не объявлен")
}
