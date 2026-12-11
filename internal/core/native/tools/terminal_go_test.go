package tools

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Запрещаемые команды (go clean -modcache, go env -w, go install) на ветке без
// реализации исполнились бы по-настоящему и испортили бы машину, на которой идут
// тесты. Поэтому все они вызываются в наборе со средой-заглушкой песочницы:
// команда либо отклоняется, либо записывается в заглушку, но не запускается.

// tgRejected — команда отклонена с текстом want, среда не вызвана.
func tgRejected(t *testing.T, cmd, want string) {
	t.Helper()
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	tgRejectedIn(t, s, env, cmd, want)
}

func tgRejectedIn(t *testing.T, s *Set, env *tsbxEnv, cmd, want string) {
	t.Helper()
	r := tsbxTerminal(t, s, cmd)
	if !r.IsError || !strings.Contains(r.Content, want) {
		t.Fatalf("%q: ожидали ошибку %q, получили IsError=%v: %s", cmd, want, r.IsError, r.Content)
	}
	if len(env.calls) != 0 {
		t.Fatalf("%q: команда ушла в среду: %+v", cmd, env.calls)
	}
}

// tgPassed — команда не отклонена и ушла в среду со своими словами.
func tgPassed(t *testing.T, cmd string) {
	t.Helper()
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	tgPassedIn(t, s, env, cmd)
}

func tgPassedIn(t *testing.T, s *Set, env *tsbxEnv, cmd string) {
	t.Helper()
	r := tsbxTerminal(t, s, cmd)
	if r.IsError {
		t.Fatalf("%q: ошибка инструмента: %s", cmd, r.Content)
	}
	words := strings.Fields(cmd)
	if len(env.calls) != 1 || env.calls[0].name != words[0] || !slices.Equal(env.calls[0].args, words[1:]) {
		t.Fatalf("%q: ожидали один вызов среды с теми же словами, получили %+v", cmd, env.calls)
	}
}

func TestTerminalGoSubcommandRejected(t *testing.T) {
	for _, cmd := range []string{
		"go get example.com/x",
		"go install ./...",
		"go telemetry on",
		"go bug",
		"go tool pprof cpu.out",
		"go",
		"go -C sub get example.com/x",
	} {
		tgRejected(t, cmd, "command not allowed")
	}
}

func TestTerminalGoSubcommandAllowed(t *testing.T) {
	subs := strings.Fields("build clean doc env fix fmt generate help list mod run test version vet work")
	if len(subs) != 15 {
		t.Fatalf("подкоманд %d, ожидали 15", len(subs))
	}
	for _, sub := range subs {
		tgPassed(t, "go "+sub)
	}
}

func TestTerminalGoSubcommandTestOnlyMode(t *testing.T) {
	for _, cmd := range []string{"go get example.com/x", "go install ./..."} {
		env := &tsbxEnv{}
		s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeTestOnly, Sandbox: env})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		tgRejectedIn(t, s, env, cmd, "command not allowed")
		tgPassedIn(t, s, env, "go test ./...")
	}
}

func TestTerminalGoEnvWriteRejected(t *testing.T) {
	for _, cmd := range []string{
		"go env -w GOPROXY=direct",
		"go env --w GOPROXY=direct",
		"go env -w=true GOFLAGS=-x",
		"go env -u GOPROXY",
		"go env -json --u=true GOPROXY",
	} {
		tgRejected(t, cmd, "command not allowed")
	}
}

func TestTerminalGoCleanCachesRejected(t *testing.T) {
	for _, cmd := range []string{
		"go clean -modcache",
		"go clean --modcache",
		"go clean -modcache=true",
		"go clean -cache",
		"go clean -testcache",
		"go clean -fuzzcache",
		"go clean -i ./...",
		"go clean -n -r -cache",
		"go clean -- -modcache",
	} {
		tgRejected(t, cmd, "command not allowed")
	}
}

func TestTerminalGoDocServerRejected(t *testing.T) {
	for _, cmd := range []string{"go doc -http", "go doc --http=:6060 fmt"} {
		tgRejected(t, cmd, "command not allowed")
	}
}

// tgAllowGo — набор со средой-заглушкой и своим белым списком из одной записи go.
func tgAllowGo(t *testing.T) (*Set, *tsbxEnv) {
	t.Helper()
	env := &tsbxEnv{}
	s, err := New(Options{Root: t.TempDir(), Mode: executor.ModeImplement, Allow: []string{"go"}, Sandbox: env})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, env
}

func TestTerminalGoFlagsWithOwnWhitelist(t *testing.T) {
	for _, cmd := range []string{
		"go env -w GOPROXY=direct",
		"go clean -modcache",
		"go -C sub env -w GOPROXY=direct",
		"go -C sub clean -modcache",
	} {
		s, env := tgAllowGo(t)
		tgRejectedIn(t, s, env, cmd, "command not allowed")
	}
	s, env := tgAllowGo(t)
	tgPassedIn(t, s, env, "go tool cover -func=c.out")
	// Одно слово: подкоманды нет, срезы слов не должны выходить за границу.
	s, env = tgAllowGo(t)
	tgPassedIn(t, s, env, "go")
}

func TestTerminalGoOrdinaryFlags(t *testing.T) {
	for _, cmd := range []string{
		"go env GOOS",
		"go env -json",
		"go clean",
		"go clean -n -x ./...",
		"go clean -installsuffix=x ./...",
		"go clean cache",
		"go doc -all fmt",
		"go run ./cmd/x -http=:8080",
		"go list -u -m all",
		"go build -modcacherw ./...",
		"go build -o bin/x ./cmd/x",
		"go mod vendor",
		"go mod tidy",
		"go test -i ./...",
	} {
		tgPassed(t, cmd)
	}
}

func TestTerminalGoRunsWithoutNetwork(t *testing.T) {
	t.Setenv("GOPROXY", "https://proxy.example")
	t.Setenv("GONOPROXY", "corp.example")
	t.Setenv("GOSUMDB", "sum.example")
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	cmd := "go env GOPROXY GONOPROXY GOSUMDB"
	r := tpTerminal(t, s, cmd)
	tpWantRun(t, cmd, r)
	if !strings.HasPrefix(r.Content, "exit=0") {
		t.Fatalf("%q: ненулевой код: %s", cmd, r.Content)
	}
	if got := strings.Fields(strings.TrimPrefix(r.Content, "exit=0")); !slices.Equal(got, []string{"off", "none", "off"}) {
		t.Fatalf("%q: ожидали off, none, off, получили %q", cmd, got)
	}
}

func TestTerminalGoWriteIntoGit(t *testing.T) {
	for _, cmd := range []string{
		"go build -o .git/hooks/pre-commit ./cmd/x",
		"go build -o=.git/hooks/pre-commit ./cmd/x",
		"go test -coverprofile=.git/c.out ./...",
		"go test -coverprofile .GIT/c.out ./...",
		"go build -o sub/.git/x ./cmd/x",
		"gofmt -cpuprofile=.git/p.out a.go",
	} {
		tgRejected(t, cmd, "writing to .git is forbidden")
	}
}

func TestTerminalGoWriteThroughSymlink(t *testing.T) {
	for _, cmd := range []string{"go build -o link ./cmd/x", "go test -coverprofile=link ./...", "gofmt -cpuprofile=link a.txt"} {
		env := &tsbxEnv{}
		s, root := tsbxSet(t, env)
		put(t, root, "a.txt", "hello\n")
		if err := os.Symlink("a.txt", filepath.Join(root, "link")); err != nil {
			t.Skipf("символические ссылки недоступны: %v", err)
		}
		tgRejectedIn(t, s, env, cmd, "symbolic link")
	}
}

func TestTerminalGoOrdinaryPaths(t *testing.T) {
	for _, cmd := range []string{
		"go build -o bin/x ./cmd/x",
		"go test -coverprofile=c.out -run=TestA ./...",
		"go vet ./...",
	} {
		tgPassed(t, cmd)
	}
}

func TestTerminalGoSubcommandIsNotPath(t *testing.T) {
	for _, cmd := range []string{"go build ./...", "go test ./..."} {
		env := &tsbxEnv{}
		s, root := tsbxSet(t, env)
		if err := os.MkdirAll(filepath.Join(root, "out"), 0o755); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"build", "test"} {
			if err := os.Symlink("out", filepath.Join(root, name)); err != nil {
				t.Skipf("символические ссылки недоступны: %v", err)
			}
		}
		tgPassedIn(t, s, env, cmd)
	}
}

func TestTerminalNestedFlagValueOutside(t *testing.T) {
	out := filepath.Join(t.TempDir(), "x")
	for _, cmd := range []string{
		"go build -gcflags=-cpuprofile=" + out + " ./...",
		"go build -ldflags=-o=" + out + " ./...",
		"go build -ldflags=-o=" + out + "=x ./...",
		"go mod edit -replace=example.com/x=../other",
	} {
		tgRejected(t, cmd, "outside the working copy")
	}
}

func TestTerminalNestedFlagValueGitAndSecret(t *testing.T) {
	tgRejected(t, "go build -ldflags=-cpuprofile=.git/hooks/x ./...", "writing to .git is forbidden")
	tgRejected(t, "go build -gcflags=-embedcfg=.env ./...", "is a secret")
}

func TestTerminalNestedFlagValueOrdinary(t *testing.T) {
	for _, cmd := range []string{
		"go build -ldflags=-X=main.version=1.2 ./...",
		"go build -gcflags=all=-N ./...",
	} {
		tgPassed(t, cmd)
	}
	// У grep среда получает ещё и исключения секретов: проверяется только отсутствие отказа.
	env := &tsbxEnv{}
	s, _ := tsbxSet(t, env)
	cmd := "grep --exclude=.env -n hello f.txt"
	if r := tsbxTerminal(t, s, cmd); r.IsError || len(env.calls) != 1 {
		t.Fatalf("%q: ожидали вызов среды, получили IsError=%v, вызовы %+v: %s", cmd, r.IsError, env.calls, r.Content)
	}
}

func TestTerminalDevNull(t *testing.T) {
	for _, cmd := range []string{"go build -o /dev/null ./...", "go test -coverprofile=/dev/null ./..."} {
		tgPassed(t, cmd)
	}
	for _, cmd := range []string{"go build -o /dev/null/x ./...", "go test -coverprofile=/dev/null/x ./...", "cat /dev/zero"} {
		tgRejected(t, cmd, "outside the working copy")
	}
}

func TestTerminalReadThroughSymlinkStillAllowed(t *testing.T) {
	root := t.TempDir()
	put(t, root, "a.txt", "hello\n")
	if err := os.Symlink("a.txt", filepath.Join(root, "link")); err != nil {
		t.Skipf("символические ссылки недоступны: %v", err)
	}
	s := newSet(t, root, executor.ModeImplement)
	cmd := "cat link"
	r := tpTerminal(t, s, cmd)
	tpWantRun(t, cmd, r)
	if !strings.Contains(r.Content, "hello") {
		t.Fatalf("%q: нет содержимого: %s", cmd, r.Content)
	}
	// Значение флага у читающей команды — тоже чтение.
	cmd = "grep --file=link a.txt"
	r = tpTerminal(t, s, cmd)
	tpWantRun(t, cmd, r)
	if !strings.Contains(r.Content, "hello") {
		t.Fatalf("%q: нет совпадения: %s", cmd, r.Content)
	}
}

func TestTerminalDescriptionNamesGoRules(t *testing.T) {
	s := newSet(t, t.TempDir(), executor.ModeImplement)
	for _, spec := range s.Specs() {
		if spec.Name != "terminal" {
			continue
		}
		for _, want := range []string{"without network access", "go get", "go install"} {
			if !strings.Contains(spec.Description, want) {
				t.Fatalf("описание terminal не называет ограничение %q: %s", want, spec.Description)
			}
		}
		return
	}
	t.Fatal("нет инструмента terminal")
}

// Сценарий «Каталог назначения vendor».
func TestTerminalGoVendorTargetRejected(t *testing.T) {
	for _, cmd := range []string{
		"go mod vendor -o .",
		"go mod vendor -o=sub",
		"go mod vendor --o .",
		"go work vendor -o .",
	} {
		tgRejected(t, cmd, "command not allowed")
	}
}

// Сценарий «go.work выше рабочей копии». Всё — во временном каталоге теста.
func TestTerminalGoIgnoresOuterWorkspace(t *testing.T) {
	outer := t.TempDir()
	const work = "go 1.21\n\nuse ./app\n"
	put(t, outer, "go.work", work)
	put(t, outer, "app/go.mod", "module example.com/app\n\ngo 1.21\n")
	put(t, outer, "wt/go.mod", "module example.com/copy\n\ngo 1.21\n")
	put(t, outer, "wt/a.go", "package copy\n")
	s := newSet(t, filepath.Join(outer, "wt"), executor.ModeImplement)

	r := tpTerminal(t, s, "go env GOWORK")
	tpWantRun(t, "go env GOWORK", r)
	if got := strings.TrimSpace(strings.TrimPrefix(r.Content, "exit=0")); got != "off" {
		t.Errorf("GOWORK: ожидали off, получили %q", got)
	}
	if r := tpTerminal(t, s, "go list -m"); r.IsError || !strings.HasPrefix(r.Content, "exit=0") || !strings.Contains(r.Content, "example.com/copy") {
		t.Errorf("go list -m должен видеть модуль копии: %+v", r)
	}
	_ = tpTerminal(t, s, "go work use .")
	data, err := os.ReadFile(filepath.Join(outer, "go.work"))
	if err != nil || string(data) != work {
		t.Fatalf("go.work выше копии изменён (%v):\n%s", err, data)
	}
}

// Сценарии «go.work в корне рабочей копии» и «go.work — ссылка».
func TestTerminalGoWorkspaceInRoot(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	put(t, root, "go.mod", "module example.com/copy\n\ngo 1.21\n")
	put(t, root, "go.work", "go 1.21\n\nuse .\n")
	s := newSet(t, root, executor.ModeImplement)
	r := tpTerminal(t, s, "go env GOWORK")
	tpWantRun(t, "go env GOWORK", r)
	got := strings.TrimSpace(strings.TrimPrefix(r.Content, "exit=0"))
	want, err := filepath.EvalSymlinks(filepath.Join(root, "go.work"))
	if err != nil {
		t.Fatal(err)
	}
	if real, err := filepath.EvalSymlinks(got); err != nil || real != want {
		t.Fatalf("GOWORK: ожидали %q, получили %q (%v)", want, got, err)
	}

	t.Setenv("GOWORK", "")
	linked := t.TempDir()
	put(t, linked, "go.mod", "module example.com/copy\n\ngo 1.21\n")
	if err := os.Symlink(want, filepath.Join(linked, "go.work")); err != nil {
		t.Skipf("ссылки недоступны: %v", err)
	}
	r = tpTerminal(t, newSet(t, linked, executor.ModeImplement), "go env GOWORK")
	if got := strings.TrimSpace(strings.TrimPrefix(r.Content, "exit=0")); got != "off" {
		t.Fatalf("go.work-ссылка: ожидали off, получили %q", got)
	}
}

// Сценарий «Имя файла со знаком равенства».
func TestTerminalFlagValueWithEqualsIsCheckedWhole(t *testing.T) {
	env := &tsbxEnv{}
	s, root := tsbxSet(t, env)
	put(t, root, ".env", "TOKEN=abc\n")
	if err := os.Symlink(".env", filepath.Join(root, "k=v")); err != nil {
		t.Skipf("ссылки недоступны: %v", err)
	}
	tgRejectedIn(t, s, env, "grep --file=k=v a.txt", "is a secret")
}
