package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженные тесты change'а own-git-config: git, который claude запускает в песочнице,
// не исполняет программы рабочей копии (design §2).

// ggRun запускает вместо claude программу, которая печатает настройки git, видимые ей.
func ggRun(t *testing.T, req ExecRequest) string {
	t.Helper()
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	bin := filepath.Join(dir, "claude.sh")
	script := "#!/bin/sh\ncat >/dev/null\ngit config --list > '" + out + "'\necho '{\"result\":\"ok\"}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	req.WorkDir, req.Timeout = t.TempDir(), 20*time.Second
	if _, err := NewCLIExecutor(bin).Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return "\n" + string(data)
}

func ggUserConfig(t *testing.T, body string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", p)
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
}

// ggLast — действующее значение настройки: последнее в выводе git config --list.
func ggLast(list, name string) string {
	i := strings.LastIndex(list, "\n"+name+"=")
	if i < 0 {
		return ""
	}
	value, _, _ := strings.Cut(list[i+len(name)+2:], "\n")
	return value
}

func TestCLISandboxGitGuard(t *testing.T) {
	ggUserConfig(t, "[core]\n\thooksPath = .githooks\n\tfsmonitor = ./mon.sh\n[hook \"Lint\"]\n\tevent = post-index-change\n\tcommand = ./lint.sh\n")
	for _, user := range []struct{ name, count, abbrev string }{
		{"настроек в окружении нет", "", ""},
		{"настройка пользователя", "1", "12"},
		{"ноль", "0", ""},
	} {
		t.Run(user.name, func(t *testing.T) {
			t.Setenv("GIT_CONFIG_COUNT", user.count)
			t.Setenv("GIT_CONFIG_KEY_0", "core.abbrev")
			t.Setenv("GIT_CONFIG_VALUE_0", "12")
			ignore := esbxRequest(ModeReadOnly, nil)
			ignore.IgnoreRepoSettings = true
			for name, req := range map[string]ExecRequest{
				"локальная": ssetRequest(ModeImplement, sandbox.Host{}), "локальная, чтение": ssetRequest(ModeReadOnly, sandbox.Host{}),
				"платная": esbxRequest(ModeTestOnly, sandbox.Host{}), "повторный выбор": ignore,
			} {
				list := ggRun(t, req)
				for key, want := range map[string]string{
					"safe.barerepository": "explicit", "core.hookspath": "/dev/null", "core.fsmonitor": "false",
					"hook.Lint.enabled": "false", "core.abbrev": user.abbrev,
				} {
					if got := ggLast(list, key); got != want {
						t.Errorf("%s: %s = %q, ожидали %q", name, key, got, want)
					}
				}
			}
		})
	}
}

func TestCLINoSandboxNoGitGuard(t *testing.T) {
	ggUserConfig(t, "[core]\n\thooksPath = .githooks\n")
	for name, req := range map[string]ExecRequest{"локальная": ssetRequest(ModeImplement, nil), "платная": esbxRequest(ModeReadOnly, nil)} {
		list := ggRun(t, req)
		if got := ggLast(list, "core.hookspath"); got != ".githooks" {
			t.Errorf("%s: core.hooksPath = %q без песочницы", name, got)
		}
		if got := ggLast(list, "safe.barerepository"); got != "" {
			t.Errorf("%s: safe.bareRepository = %q без песочницы", name, got)
		}
	}
}

// Настройки git не читаются — claude не запускается: хуки отключить нечем.
func TestCLISandboxBrokenGitConfig(t *testing.T) {
	ggUserConfig(t, "[broken\n")
	req := esbxRequest(ModeReadOnly, sandbox.Host{})
	req.WorkDir, req.Timeout = t.TempDir(), 20*time.Second
	mark := filepath.Join(t.TempDir(), "started")
	bin := filepath.Join(t.TempDir(), "claude.sh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n: > '"+mark+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := NewCLIExecutor(bin).Run(context.Background(), req); err == nil || !strings.Contains(err.Error(), "bad config") {
		t.Errorf("ожидалась ошибка настроек git, получено %v", err)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("claude запущен")
	}
}
