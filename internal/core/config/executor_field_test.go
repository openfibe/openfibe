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
