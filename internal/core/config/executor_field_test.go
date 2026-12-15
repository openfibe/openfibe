package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadGlobal(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(dir, "")
}

func TestProfileExecutorNative(t *testing.T) {
	cfg, err := loadGlobal(t, "profiles:\n  basalt:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:8004\n    executor: native\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Profiles["basalt"].Executor; got != "native" {
		t.Fatalf("Executor = %q", got)
	}
}

func TestProfileExecutorUnknown(t *testing.T) {
	_, err := loadGlobal(t, "profiles:\n  basalt:\n    kind: local_stand\n    family: qwen\n    executor: llama\n")
	if err == nil || !strings.Contains(err.Error(), "basalt") || !strings.Contains(err.Error(), "executor") {
		t.Fatalf("ожидалась ошибка с именем профиля и executor, получено %v", err)
	}
}

func TestProfileExecutorNativeNotLocal(t *testing.T) {
	_, err := loadGlobal(t, "profiles:\n  claude-sonnet:\n    kind: claude_sub\n    family: claude\n    executor: native\n")
	if err == nil || !strings.Contains(err.Error(), "claude-sonnet") {
		t.Fatalf("ожидалась ошибка с именем профиля, получено %v", err)
	}
}

// Спека stand-profiles «Поле профиля `executor`»: пустое поле — native у локального
// профиля и cli у остальных; само поле загрузка не заполняет.
func TestProfileExecutorDefault(t *testing.T) {
	for _, tc := range []struct{ kind, field, want string }{
		{"local_stand", "", ExecutorNative},
		{"local_stand\n    program: /opt/agent", "", ExecutorCLI},
		{"cli_template", "", ExecutorCLI},
		{"local_stand", "cli", ExecutorCLI},
		{"local_stand", "native", ExecutorNative},
		{"claude_sub", "", ExecutorCLI},
	} {
		y := "profiles:\n  p:\n    kind: " + tc.kind + "\n    family: qwen\n"
		if tc.field != "" {
			y += "    executor: " + tc.field + "\n"
		}
		cfg, err := loadGlobal(t, y)
		if err != nil {
			t.Fatalf("%+v: %v", tc, err)
		}
		p := cfg.Profiles["p"]
		if p.Executor != tc.field || p.ExecutorName() != tc.want {
			t.Errorf("%+v: поле %q, исполнитель %q", tc, p.Executor, p.ExecutorName())
		}
	}
	if got := (Profile{Kind: KindAPI}).ExecutorName(); got != ExecutorNative {
		t.Errorf("api: %q", got)
	}
	if got := (Profile{}).ExecutorName(); got != ExecutorCLI {
		t.Errorf("без вида: %q", got)
	}
}
