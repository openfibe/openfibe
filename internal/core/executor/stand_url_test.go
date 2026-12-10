package executor

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженный тест change'а local-lane-edges: без адреса стенда claude ушёл бы
// на сервер Anthropic (design §3).
func TestCLIRequiresStandURL(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "started")
	bin := filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\n: > '"+mark+"'\necho '{\"result\":\"ok\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(p config.Profile) error {
		p.Name, p.Model = "p", "m"
		_, err := NewCLIExecutor(bin).Run(context.Background(), ExecRequest{WorkDir: dir, Prompt: "x", Profile: p, Mode: ModeReadOnly, Timeout: 10 * time.Second})
		return err
	}
	for _, p := range []config.Profile{
		{Kind: config.KindLocalStand},
		{Kind: config.KindLocalStand, BaseURL: "  "},
		{Kind: config.KindLocalStand, Lane: config.LanePaid, Program: bin},
	} {
		if err := run(p); err == nil || !strings.Contains(err.Error(), "base_url") {
			t.Errorf("%+v: ожидалась ошибка о base_url, получено %v", p, err)
		}
		if _, err := os.Stat(mark); err == nil {
			t.Fatalf("%+v: программа агента запущена", p)
		}
	}
	if err := run(config.Profile{Kind: config.KindClaudeSub}); err != nil {
		t.Fatalf("платный профиль: %v", err)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatal("платный профиль: программа агента не запущена")
	}
}

// Сохранённый вход в шлюз claude сильнее адреса стенда: на локальном профиле он
// отключён, на платном — аккаунт пользователя и нужен (design §2).
func TestCLIStandIgnoresSavedLogin(t *testing.T) {
	const managed, creds = "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST", "CLAUDE_CODE_HOST_CREDS_FILE"
	t.Setenv(managed, "0")
	t.Setenv(creds, "/x")
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		for _, env := range []sandbox.Env{nil, sandbox.Host{}} {
			args, penv := e.buildInvocation(ssetRequest(mode, env))
			set := ssetEnv(t, args)
			for name, want := range map[string]string{managed: "1", creds: ""} {
				if v, ok := set[name]; !ok || v != want {
					t.Errorf("%s, --settings: %s = %q (%v), ожидали %q", mode, name, v, ok, want)
				}
				if v, ok := ssetLast(penv, name); !ok || v != want {
					t.Errorf("%s, окружение: %s = %q (%v), ожидали %q", mode, name, v, ok, want)
				}
			}
		}
	}
	os.Unsetenv(managed)
	os.Unsetenv(creds)
	_, penv := e.buildInvocation(esbxRequest(ModeReadOnly, nil))
	for _, name := range []string{managed, creds} {
		if v, ok := ssetLast(penv, name); ok {
			t.Errorf("платный профиль получил %s = %q", name, v)
		}
	}
}
