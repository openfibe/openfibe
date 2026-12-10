package executor

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Замороженные тесты change'а local-lane-stays-local: запросы локального профиля
// не уходят со стенда (design §1).

// ssetBlank — переменные, которые уводят запросы к другому провайдеру или несут
// учётные данные пользователя.
var ssetBlank = []string{
	"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_UNIX_SOCKET",
	"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
	"CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS",
	"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_GATEWAY",
}

func ssetRequest(mode Mode, env sandbox.Env) ExecRequest {
	req := esbxRequest(mode, env)
	req.Profile = config.Profile{
		Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree,
		BaseURL: "http://127.0.0.1:8004/", Model: "qwen/x", ContextWindow: 1234,
	}
	return req
}

// ssetParse разбирает флаг --settings; флаг обязан встретиться один раз и до списков
// инструментов.
func ssetParse(t *testing.T, args []string) map[string]json.RawMessage {
	t.Helper()
	i := slices.Index(args, "--settings")
	if i < 0 || i+1 >= len(args) || slices.Contains(args[i+1:], "--settings") {
		t.Fatalf("--settings должен быть ровно один и со значением: %q", args)
	}
	if a := slices.Index(args, "--allowedTools"); a >= 0 && a < i {
		t.Fatalf("--settings после списка инструментов: %q", args)
	}
	var s map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args[i+1]), &s); err != nil {
		t.Fatalf("--settings — не JSON: %v: %s", err, args[i+1])
	}
	return s
}

// ssetEnv — раздел env флага --settings; кроме него допустим только sandbox.
func ssetEnv(t *testing.T, args []string) map[string]string {
	t.Helper()
	s := ssetParse(t, args)
	var env map[string]string
	if err := json.Unmarshal(s["env"], &env); err != nil || env == nil {
		t.Fatalf("в --settings нет раздела env: %v: %s", err, s["env"])
	}
	for name := range s {
		if name != "env" && name != "sandbox" {
			t.Fatalf("в --settings лишний раздел %q", name)
		}
	}
	return env
}

// ssetLast — действующее значение переменной: у повторённой побеждает последнее.
func ssetLast(env []string, name string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], name+"="); ok {
			return v, true
		}
	}
	return "", false
}

func TestCLIStandSettings(t *testing.T) {
	for _, name := range ssetBlank {
		t.Setenv(name, "user-value")
	}
	t.Setenv("ANTHROPIC_BASE_URL", "http://proxy.example")
	want := map[string]string{
		"ANTHROPIC_BASE_URL":             "http://127.0.0.1:8004",
		"ANTHROPIC_API_KEY":              "local",
		"ANTHROPIC_MODEL":                "qwen/x",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "qwen/x",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "qwen/x",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "qwen/x",
		"CLAUDE_CODE_SUBAGENT_MODEL":     "qwen/x",
		"CLAUDE_CODE_MAX_CONTEXT_TOKENS": "1234",
	}
	for _, name := range ssetBlank {
		want[name] = ""
	}

	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeTestOnly, ModeReadOnly} {
		for _, box := range []sandbox.Env{nil, sandbox.Host{}} {
			args, env := e.buildInvocation(ssetRequest(mode, box))
			got := ssetEnv(t, args)
			for name, value := range want {
				if v, ok := got[name]; !ok || v != value {
					t.Errorf("%s, --settings: %s = %q (задана: %v), ожидали %q", mode, name, v, ok, value)
				}
				if v, ok := ssetLast(env, name); !ok || v != value {
					t.Errorf("%s, окружение: %s = %q (задана: %v), ожидали %q", mode, name, v, ok, value)
				}
			}
			if !slices.Contains(args, "--bare") {
				t.Errorf("%s: нет --bare: %q", mode, args)
			}
		}
	}
}

// Платная полоса идёт туда, куда настроил пользователь.
func TestCLIPaidLaneKeepsProvider(t *testing.T) {
	t.Setenv("CLAUDE_CODE_USE_BEDROCK", "1")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "user-value")
	e := NewCLIExecutor("")
	for _, mode := range []Mode{ModeImplement, ModeReadOnly} {
		args, env := e.buildInvocation(esbxRequest(mode, nil))
		if slices.Contains(args, "--settings") && ssetParse(t, args)["env"] != nil {
			t.Errorf("%s: у платной полосы env в --settings: %q", mode, args)
		}
		for name, value := range map[string]string{"CLAUDE_CODE_USE_BEDROCK": "1", "ANTHROPIC_AUTH_TOKEN": "user-value"} {
			if v, _ := ssetLast(env, name); v != value {
				t.Errorf("%s: %s = %q, ожидали %q", mode, name, v, value)
			}
		}
	}
}
