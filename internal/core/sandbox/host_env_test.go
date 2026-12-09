package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Замороженные тесты change'а workspace-boundaries: окружение программ, запускаемых
// в рабочей копии на машине пользователя. Префикс he.

// heLayout — каталог пользователя user и «рабочая копия» user/.fibe/wt/c1 с подкаталогом sub.
// Путь раскрыт от ссылок: на macOS временный каталог сам лежит за ссылкой.
func heLayout(t *testing.T) (user, ws string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	user = filepath.Join(tmp, "user")
	ws = filepath.Join(user, ".fibe", "wt", "c1")
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	return user, ws
}

func heWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func heGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// heSh исполняет команду шелла через Host и возвращает код выхода и общий вывод.
func heSh(t *testing.T, dir, cmd string) (int, string) {
	t.Helper()
	res, _ := Host{}.Run(context.Background(), dir, "sh", "-c", cmd)
	return res.ExitCode, strings.TrimSpace(string(res.Stdout) + string(res.Stderr))
}

// heVar — действующее (последнее) значение переменной в списке окружения.
func heVar(env []string, name string) (string, bool) {
	val, ok := "", false
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			val, ok = v, true
		}
	}
	return val, ok
}

func TestHostGitDoesNotClimbToUserRepo(t *testing.T) {
	user, ws := heLayout(t)
	heGit(t, user, "init", "-q")
	for _, cmd := range []string{"git status", "cd sub && git status"} {
		code, out := heSh(t, ws, cmd)
		if code == 0 || !strings.Contains(out, "not a git repository") {
			t.Errorf("%q в копии без .git: код %d\n%s", cmd, code, out)
		}
	}
}

func TestHostGitWorksInSubdirOfCopy(t *testing.T) {
	user, ws := heLayout(t)
	heGit(t, user, "init", "-q")
	heGit(t, ws, "init", "-q")
	code, out := heSh(t, ws, "cd sub && git rev-parse --show-toplevel")
	if code != 0 || out != ws {
		t.Fatalf("код %d, вывод %q, ожидали %q", code, out, ws)
	}
}

func TestHostEnvKeepsUserCeiling(t *testing.T) {
	_, ws := heLayout(t)
	t.Setenv("GIT_CEILING_DIRECTORIES", "/srv/a")
	_, out := heSh(t, ws, `printf %s "$GIT_CEILING_DIRECTORIES"`)
	list := filepath.SplitList(out)
	if !slices.Contains(list, "/srv/a") || !slices.Contains(list, filepath.Dir(ws)) {
		t.Fatalf("GIT_CEILING_DIRECTORIES=%q", out)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", "")
	if v, _ := heVar(HostEnv(ws), "GIT_CEILING_DIRECTORIES"); v != filepath.Dir(ws) {
		// Пустой элемент списка меняет смысл следующих: git перестаёт раскрывать в них ссылки.
		t.Fatalf("пустое значение пользователя: GIT_CEILING_DIRECTORIES=%q", v)
	}
}

func TestHostEnvGoWorkAboveIsOff(t *testing.T) {
	user, ws := heLayout(t)
	heWrite(t, filepath.Join(user, "go.work"), "go 1.22\n\nuse .\n")
	code, out := heSh(t, ws, "go env GOWORK")
	if code != 0 || out != "off" {
		t.Fatalf("go env GOWORK: код %d, %q", code, out)
	}
}

func TestHostEnvGoWorkAboveRealPath(t *testing.T) {
	user, ws := heLayout(t)
	heWrite(t, filepath.Join(user, "go.work"), "go 1.22\n\nuse .\n")
	link := filepath.Join(filepath.Dir(user), "elsewhere")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	if v, ok := heVar(HostEnv(link), "GOWORK"); !ok || v != "off" {
		t.Fatalf("GOWORK=%q (задано: %v), ожидали off", v, ok)
	}
}

func TestHostEnvGoWorkInCopyIsUsed(t *testing.T) {
	user, ws := heLayout(t)
	heWrite(t, filepath.Join(user, "go.work"), "go 1.22\n\nuse .\n")
	heWrite(t, filepath.Join(ws, "go.work"), "go 1.22\n")
	code, out := heSh(t, ws, "go env GOWORK")
	if code != 0 || out != filepath.Join(ws, "go.work") {
		t.Fatalf("go env GOWORK: код %d, %q", code, out)
	}
}

func TestHostEnvWithoutGoWorkKeepsUserValue(t *testing.T) {
	_, ws := heLayout(t)
	t.Setenv("GOWORK", "/srv/a/go.work")
	if _, out := heSh(t, ws, `printf %s "$GOWORK"`); out != "/srv/a/go.work" {
		t.Fatalf("GOWORK=%q", out)
	}
	if v, ok := heVar(HostEnv(ws), "GOWORK"); ok {
		t.Fatalf("GOWORK не должен задаваться: %q", v)
	}
}

// Программа без шелла видит PWD таким, каким задан каталог команды.
func TestHostPWDWithoutShell(t *testing.T) {
	_, ws := heLayout(t)
	link := filepath.Join(filepath.Dir(ws), "link")
	if err := os.Symlink(ws, link); err != nil {
		t.Fatal(err)
	}
	for _, env := range []Env{Host{}, Host{InPlace: true}} {
		res, err := env.Run(context.Background(), link, "printenv", "PWD")
		if err != nil || strings.TrimSpace(string(res.Stdout)) != link {
			t.Fatalf("%+v: PWD=%q, ожидали %q (%v)", env, res.Stdout, link, err)
		}
	}
}

func TestHostInPlaceKeepsEnv(t *testing.T) {
	user, ws := heLayout(t)
	heGit(t, user, "init", "-q")
	heWrite(t, filepath.Join(user, "go.work"), "go 1.22\n\nuse .\n")
	res, err := Host{InPlace: true}.Run(context.Background(), ws, "sh", "-c", "git rev-parse --show-toplevel && go env GOWORK")
	if want := user + "\n" + filepath.Join(user, "go.work") + "\n"; err != nil || string(res.Stdout) != want {
		t.Fatalf("вывод %q (%v), ожидали %q", res.Stdout, err, want)
	}
}

func TestHostKeepsProcessEnv(t *testing.T) {
	_, ws := heLayout(t)
	t.Setenv("HE_MARK", "есть")
	if _, out := heSh(t, ws, `printf '%s|%s' "$HE_MARK" "$PWD"`); out != "есть|"+ws {
		t.Fatalf("окружение процесса или PWD потеряны: %q", out)
	}
}
