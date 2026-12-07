package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func probeLoad(t *testing.T, y string) (*config.Config, error) {
	t.Helper()
	g := t.TempDir()
	if err := os.WriteFile(filepath.Join(g, "profiles.yaml"), []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	return config.Load(g, t.TempDir())
}

// Зонд: executor: cli допустим для любого kind; native для kind api и значение другого
// регистра — ошибки с именем профиля.
func TestProbeExecutorCLIAnyKindNativeAPIRejected(t *testing.T) {
	cfg, err := probeLoad(t, "profiles:\n  sub:\n    kind: claude_sub\n    family: claude\n    executor: cli\n")
	if err != nil {
		t.Fatalf("cli при claude_sub: %v", err)
	}
	if cfg.Profiles["sub"].Executor != config.ExecutorCLI {
		t.Fatalf("Executor=%q", cfg.Profiles["sub"].Executor)
	}
	_, err = probeLoad(t, "profiles:\n  viaapi:\n    kind: api\n    family: claude\n    executor: native\n")
	if err == nil || !strings.Contains(err.Error(), "viaapi") {
		t.Fatalf("ожидалась ошибка с именем профиля: %v", err)
	}
	_, err = probeLoad(t, "profiles:\n  odd:\n    kind: local_stand\n    family: qwen\n    executor: Native\n")
	if err == nil || !strings.Contains(err.Error(), "odd") || !strings.Contains(err.Error(), "executor") {
		t.Fatalf("регистр значения: %v", err)
	}
}
