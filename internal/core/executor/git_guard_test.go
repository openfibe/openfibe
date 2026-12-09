package executor

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженные тесты change'а own-git-config: claude в песочнице не работает во вложенном
// bare-репозитории (design §2).

// ggConfig читает настройку git с окружением процесса claude.
func ggConfig(t *testing.T, env []string, name string) string {
	t.Helper()
	cmd := exec.Command("git", "config", "--get", name)
	cmd.Dir = t.TempDir()
	cmd.Env = append(append([]string{}, env...), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func TestCLISandboxGitGuard(t *testing.T) {
	e := NewCLIExecutor("")
	for _, user := range []struct{ name, count, abbrev string }{
		{"настроек в окружении нет", "", ""},
		{"настройка пользователя", "1", "12"},
		{"не число", "много", ""},
		{"отрицательное", "-1", ""},
	} {
		t.Run(user.name, func(t *testing.T) {
			if user.count == "" {
				t.Setenv("GIT_CONFIG_COUNT", "")
				if err := os.Unsetenv("GIT_CONFIG_COUNT"); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv("GIT_CONFIG_COUNT", user.count)
				t.Setenv("GIT_CONFIG_KEY_0", "core.abbrev")
				t.Setenv("GIT_CONFIG_VALUE_0", "12")
			}
			for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
				local, paid := ssetRequest(mode, sandbox.Host{}), esbxRequest(mode, sandbox.Host{})
				ignore := esbxRequest(mode, nil)
				ignore.IgnoreRepoSettings = true
				for name, req := range map[string]ExecRequest{"локальная": local, "платная": paid, "повторный выбор": ignore} {
					_, env := e.buildInvocation(req)
					if got := ggConfig(t, env, "safe.bareRepository"); got != "explicit" {
						t.Errorf("%s, %s: safe.bareRepository = %q", name, mode, got)
					}
					if got := ggConfig(t, env, "core.abbrev"); got != user.abbrev {
						t.Errorf("%s, %s: core.abbrev = %q, ожидали %q", name, mode, got, user.abbrev)
					}
				}
			}
		})
	}
}

func TestCLINoSandboxNoGitGuard(t *testing.T) {
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.abbrev")
	t.Setenv("GIT_CONFIG_VALUE_0", "12")
	e := NewCLIExecutor("")
	for name, req := range map[string]ExecRequest{"локальная": ssetRequest(ModeImplement, nil), "платная": esbxRequest(ModeReadOnly, nil)} {
		_, env := e.buildInvocation(req)
		if got := ggConfig(t, env, "safe.bareRepository"); got != "" {
			t.Errorf("%s: safe.bareRepository = %q без песочницы", name, got)
		}
		if got := ggConfig(t, env, "core.abbrev"); got != "12" {
			t.Errorf("%s: core.abbrev = %q", name, got)
		}
	}
}
