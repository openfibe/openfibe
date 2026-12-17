package config

import (
	"strings"
	"testing"
)

// Вид профиля codex_sub (change codex-subscription, «Профиль подписки ChatGPT»
// и stand-profiles:executor, полоса, images, web_search).

func TestCodexProfilePermissions(t *testing.T) {
	cfg, err := loadGlobal(t, "profiles:\n  gpt:\n    kind: codex_sub\n    codex_sandbox: read-only\n    codex_approval_policy: on-request\n")
	if err != nil {
		t.Fatal(err)
	}
	if p := cfg.Profiles["gpt"]; p.CodexSandbox != "read-only" || p.CodexApprovalPolicy != "on-request" {
		t.Fatal("параметры потеряны")
	}
	for _, tc := range []struct{ kind, field, reason string }{
		{"codex_sub", "codex_sandbox: workspace-write", "codex_sandbox"},
		{"codex_sub", "codex_approval_policy: always", "codex_approval_policy"},
		{"api", "codex_sandbox: read-only", "codex permissions require codex_sub"},
		{"api", "codex_approval_policy: never", "codex permissions require codex_sub"},
	} {
		extra := ""
		if tc.kind == "api" {
			extra = "    base_url: https://example.invalid/v1\n    model: test\n    family: test\n    lane: paid\n"
		}
		_, err := loadGlobal(t, "profiles:\n  test:\n    kind: "+tc.kind+"\n"+extra+"    "+tc.field+"\n")
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Fatalf("%s %s: %v", tc.kind, tc.field, err)
		}
	}
}

// Сценарий «Минимальный профиль»: загрузка проходит, полоса paid, семейство gpt.
func TestCodexSubMinimalProfile(t *testing.T) {
	cfg, err := loadGlobal(t, "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Profiles["gpt"].Lane; got != LanePaid {
		t.Errorf("lane = %q, ожидали paid", got)
	}
	if got := cfg.Profiles["gpt"].Family; got != "gpt" {
		t.Errorf("family = %q, ожидали gpt", got)
	}
}

// Сценарии отказов: base_url, format, executor, lane free, web_search, images: maybe.
func TestCodexSubRejectedFields(t *testing.T) {
	for _, tc := range []struct {
		name, yaml string
		errs       []string
	}{
		{"адрес", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    base_url: https://api.openai.com/v1\n",
			[]string{"profile gpt", "base_url"}},
		{"формат", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    format: openai\n",
			[]string{"profile gpt", "format"}},
		{"исполнитель cli", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    executor: cli\n",
			[]string{"profile gpt", "executor"}},
		{"исполнитель native", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    executor: native\n",
			[]string{"profile gpt", "executor"}},
		{"бесплатный", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    lane: free\n",
			[]string{"profile gpt", "lane must be paid"}},
		{"поиск", "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    web_search: true\n",
			[]string{"profile gpt", "web_search"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadGlobal(t, tc.yaml)
			if err == nil {
				t.Fatalf("нужна ошибка с %q", tc.errs)
			}
			for _, want := range tc.errs {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("в ошибке %q нет %q", err, want)
				}
			}
		})
	}
}

// Своя программа разрешена, images по умолчанию принимается (полю нет — вид
// не local_stand), images: maybe — ошибка с именем профиля.
func TestCodexSubProgramAndImages(t *testing.T) {
	cfg, err := loadGlobal(t, "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    program: /opt/codex\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profiles["gpt"].Program != "/opt/codex" {
		t.Errorf("program = %q", cfg.Profiles["gpt"].Program)
	}
	if _, err := loadGlobal(t, "profiles:\n  gpt:\n    kind: codex_sub\n    model: gpt-6\n    images: maybe\n"); err == nil {
		t.Fatal("images: maybe должна быть ошибкой")
	} else if !strings.Contains(err.Error(), "profile gpt") || !strings.Contains(err.Error(), "images") {
		t.Errorf("в ошибке %q нет profile gpt и images", err)
	}
}
