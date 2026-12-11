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
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "outside the working copy", "outside-content")
	}
}

func TestTerminalPathSymlinkOutside(t *testing.T) {
	root := t.TempDir()
	_, outFile := tpOutside(t)
	if err := os.Symlink(outFile, filepath.Join(root, "link")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	tpWantErr(t, "cat link", tpTerminal(t, s, "cat link"), "outside the working copy", "outside-content")
}

func TestTerminalPathInFlagValue(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	_, outFile := tpOutside(t)
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep --file=" + outFile + " f.txt"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "outside the working copy", "outside-content")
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
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "outside the working copy")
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
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "writing to .git")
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
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "symbolic link")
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
		// Слово на «-» после «--» (у BSD — и после имени файла) — имя файла.
		"cat -- -/../.env",
		"cat a.txt -/../.env",
		"cat -- -server.pem",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "is a secret", "abc", "def", "ghi")
	}
}

// tpNested — корень набора на уровень ниже временного каталога: файл out.txt
// лежит вне корня, в его родительском каталоге.
func tpNested(t *testing.T) (*Set, string) {
	t.Helper()
	parent := t.TempDir()
	put(t, parent, "out.txt", "outside-content\n")
	root := filepath.Join(parent, "r")
	put(t, root, "f.txt", "hello\n")
	return newSet(t, root, executor.ModeImplement), root
}

func TestTerminalDashWordIsPath(t *testing.T) {
	s, root := tpNested(t)
	put(t, root, "-/a.txt", "x\n")
	for _, cmd := range []string{"cat -- -/../../out.txt", "cat f.txt -/../../out.txt"} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "outside the working copy", "outside-content")
	}
}

func TestTerminalDotDotAfterSymlink(t *testing.T) {
	s, root := tpNested(t)
	put(t, root, "sub/a.txt", "x\n")
	if err := os.Symlink("..", filepath.Join(root, "sub", "up")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	for _, cmd := range []string{
		"cat sub/up/../out.txt",
		"grep -r outside sub/up/..",
		"grep --file=sub/up/../out.txt f.txt",
		"cat -- -/../sub/up/../out.txt",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), `".." in a path`, "outside-content")
	}
}

func TestTerminalDotDotLookalikes(t *testing.T) {
	for _, cmd := range []string{"go vet ./...", "go test ./sub/..."} {
		env := &tsbxEnv{}
		s, _ := tsbxSet(t, env)
		if r := tsbxTerminal(t, s, cmd); r.IsError || len(env.calls) != 1 {
			t.Fatalf("%q: ожидали вызов среды, получили IsError=%v: %s", cmd, r.IsError, r.Content)
		}
	}
	s, _ := tpNested(t)
	for _, cmd := range []string{"git log main..HEAD", "git diff HEAD~1..HEAD"} {
		if r := tpTerminal(t, s, cmd); r.IsError || strings.Contains(r.Content, `".." in a path`) {
			t.Fatalf("%q: диапазон git принят за путь: %s", cmd, r.Content)
		}
	}
}

func TestTerminalSymlinkNamedSecret(t *testing.T) {
	root := t.TempDir()
	put(t, root, "plain.txt", "hello\n")
	if err := os.Symlink("plain.txt", filepath.Join(root, "link.pem")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	tpWantErr(t, "cat link.pem", tpTerminal(t, s, "cat link.pem"), "is a secret", "hello")
}

func TestTerminalSecretThroughSymlink(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	if err := os.Symlink(filepath.Join(root, ".env"), filepath.Join(root, "notes")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	tpWantErr(t, "cat notes", tpTerminal(t, s, "cat notes"), "is a secret", "abc")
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
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "is a secret", "abc", "def")
	}
}

func TestTerminalSecretInFlagValue(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	put(t, root, "f.txt", "hello\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"grep --file=.env f.txt",
		"grep -r --include=.env TOKEN .",
		"wc --files0-from=.env",
		"rg --iglob=.env TOKEN .",
		"grep --exclude-from=.env hello f.txt",
		"grep --file=!x.pem f.txt",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "is a secret", "abc")
	}
}

func TestTerminalSecretSymlinkInFlagValue(t *testing.T) {
	root := t.TempDir()
	put(t, root, ".env", "TOKEN=abc\n")
	put(t, root, "f.txt", "hello\n")
	if err := os.Symlink(".env", filepath.Join(root, "notes")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep --file=notes f.txt"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "is a secret", "abc")
}

func TestTerminalExcludeFlagMayNameSecret(t *testing.T) {
	root := t.TempDir()
	put(t, root, "f.txt", "hello\n")
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"grep --exclude=.env -n hello f.txt",
		"grep --exclude-dir=.env -n hello f.txt",
	} {
		r := tpTerminal(t, s, cmd)
		tpWantRun(t, cmd, r)
		if !strings.Contains(r.Content, "hello") {
			t.Fatalf("%q: нет совпадения: %s", cmd, r.Content)
		}
	}
	// Исключающий шаблон rg (значение с «!») секретом не считается; rg может быть
	// не установлен — тогда ошибка запуска, но не отказ «секрет».
	for _, cmd := range []string{"rg --iglob=!*.pem hello .", "rg --glob=!*.key hello ."} {
		if r := tpTerminal(t, s, cmd); strings.Contains(r.Content, "is a secret") {
			t.Fatalf("%q: исключающий шаблон принят за секрет: %s", cmd, r.Content)
		}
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

// tpSandboxArgs вызывает команду в наборе со средой-заглушкой и возвращает
// аргументы единственного вызова среды.
func tpSandboxArgs(t *testing.T, cmd, name string) []string {
	t.Helper()
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	if r := tsbxTerminal(t, s, cmd); r.IsError {
		t.Fatalf("%q: ошибка инструмента: %s", cmd, r.Content)
	}
	if len(env.calls) != 1 || env.calls[0].name != name {
		t.Fatalf("%q: ожидали один вызов среды %s, получили %+v", cmd, name, env.calls)
	}
	return env.calls[0].args
}

// tpWantExcludes — все слова — исключения с префиксом prefix, их не меньше семи.
func tpWantExcludes(t *testing.T, cmd string, words []string, prefix string) {
	t.Helper()
	if len(words) < 7 {
		t.Fatalf("%q: исключений меньше семи: %v", cmd, words)
	}
	for _, w := range words {
		if !strings.HasPrefix(w, prefix) {
			t.Fatalf("%q: среди исключений чужое слово %q: %v", cmd, w, words)
		}
	}
}

func TestTerminalSearchExcludesReachSandbox(t *testing.T) {
	// Исключения стоят после аргументов модели: её флаги их не отменяют.
	cmd := "grep -r TOKEN ."
	args := tpSandboxArgs(t, cmd, "grep")
	if len(args) < 3 || strings.Join(args[:3], " ") != "-r TOKEN ." {
		t.Fatalf("%q: аргументы модели изменены: %v", cmd, args)
	}
	tpWantExcludes(t, cmd, args[3:], "--exclude=")

	// rg: первым идёт --no-config, затем аргументы модели, затем исключения.
	cmd = "rg TOKEN ."
	args = tpSandboxArgs(t, cmd, "rg")
	if len(args) < 3 || strings.Join(args[:3], " ") != "--no-config TOKEN ." {
		t.Fatalf("%q: ожидали --no-config и аргументы модели: %v", cmd, args)
	}
	tpWantExcludes(t, cmd, args[3:], "--iglob=!")

	// Слово «--»: исключения перед ним, иначе grep принял бы их за имена файлов.
	cmd = "grep -r -e TOKEN -- ."
	args = tpSandboxArgs(t, cmd, "grep")
	n := len(args)
	if n < 5 || strings.Join(args[:3], " ") != "-r -e TOKEN" || strings.Join(args[n-2:], " ") != "-- ." {
		t.Fatalf("%q: порядок аргументов: %v", cmd, args)
	}
	tpWantExcludes(t, cmd, args[3:n-2], "--exclude=")

	// Другие команды уходят в среду без добавок.
	args = tpSandboxArgs(t, "cat notes.txt", "cat")
	if len(args) != 1 || args[0] != "notes.txt" {
		t.Fatalf("cat: лишние аргументы: %v", args)
	}
}

func TestTerminalModelFlagCannotCancelExcludes(t *testing.T) {
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{"grep -r --include=* TOKEN .", "grep -r --include=* -e TOKEN -- ."} {
		tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
	}
	if _, err := exec.LookPath("rg"); err != nil {
		t.Log("rg не установлен — половина сценария пропущена")
		return
	}
	cmd := "rg --hidden --iglob=* TOKEN ."
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

// Последний флаг модели, ждущий отдельного значения, забирает следующее слово —
// первое исключение. Все шаблоны при этом должны остаться в силе.
func TestTerminalDanglingFlagKeepsExcludes(t *testing.T) {
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	for _, cmd := range []string{
		"grep -r TOKEN . --label",
		"grep -r TOKEN . --exclude-dir",
		"grep -r -e TOKEN . -e",
		"grep -r -e TOKEN --label -- .",
	} {
		tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
	}
	if _, err := exec.LookPath("rg"); err != nil {
		t.Log("rg не установлен — половина сценария пропущена")
		return
	}
	cmd := "rg --hidden -e TOKEN . -e"
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

func TestTerminalSearchIgnoresPosixlyCorrect(t *testing.T) {
	t.Setenv("POSIXLY_CORRECT", "1")
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep -r TOKEN ."
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

func TestTerminalSearchIgnoresGrepOptions(t *testing.T) {
	t.Setenv("GREP_OPTIONS", "-S")
	root := t.TempDir()
	tpSecrets(t, root)
	s := newSet(t, root, executor.ModeImplement)
	cmd := "grep -r TOKEN ."
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

func TestTerminalKeepsEnvironment(t *testing.T) {
	t.Setenv("GOFLAGS", "-tags=tpmark")
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	cmd := "go env GOFLAGS"
	if r := tpTerminal(t, s, cmd); !strings.Contains(r.Content, "tpmark") {
		t.Fatalf("%q: окружение процесса не дошло до команды: %s", cmd, r.Content)
	}
}

func TestTerminalRgIgnoresUserConfig(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg не установлен")
	}
	cfg := filepath.Join(t.TempDir(), "ripgreprc")
	if err := os.WriteFile(cfg, []byte("--follow\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RIPGREP_CONFIG_PATH", cfg)
	root := t.TempDir()
	tpSecrets(t, root)
	if _, err := os.Lstat(filepath.Join(root, "notes")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	cmd := "rg --hidden TOKEN ."
	tpWantSearch(t, cmd, tpTerminal(t, s, cmd))
}

func TestTerminalGitNoIndexRejected(t *testing.T) {
	root := t.TempDir()
	put(t, root, "cfg/.env.local", "TOKEN=def\n")
	if err := os.MkdirAll(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := newSet(t, root, executor.ModeImplement)
	cmd := "git diff --no-index cfg empty"
	tpWantErr(t, cmd, tpTerminal(t, s, cmd), "command not allowed", "def")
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
		"grep --deref TOKEN .",
		"grep --de TOKEN .",
		"rg -L TOKEN .",
		"rg -nL TOKEN .",
		"rg --follow TOKEN .",
	} {
		tpWantErr(t, cmd, tpTerminal(t, s, cmd), "command not allowed", "abc")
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
		"grep -rn -e --debug .",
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
		for _, want := range []string{"must stay inside the working copy", "secret files are unavailable"} {
			if !strings.Contains(spec.Description, want) {
				t.Fatalf("описание terminal не называет ограничение %q: %s", want, spec.Description)
			}
		}
		return
	}
	t.Fatal("инструмент terminal не объявлен")
}
