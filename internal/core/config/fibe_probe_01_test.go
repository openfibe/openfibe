package config_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Зонд: отрицательный срок в глобальном слое — ошибка с именем ключа и путём слоя; пустая
// конфигурация не выводит gate_timeout_min в JSON (omitempty); положительное значение — выводит.
func TestProbeGateTimeoutNegativeGlobalLayerAndOmitEmpty(t *testing.T) {
	g := t.TempDir()
	r := t.TempDir()
	path := filepath.Join(g, "profiles.yaml")
	if err := os.WriteFile(path, []byte("gate_timeout_min: -3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := config.Load(g, r)
	if err == nil {
		t.Fatal("ожидали ошибку для отрицательного gate_timeout_min в глобальном слое")
	}
	if !strings.Contains(err.Error(), "gate_timeout_min") || !strings.Contains(err.Error(), "-3") || !strings.Contains(err.Error(), path) {
		t.Fatalf("ошибка должна называть ключ, значение и путь слоя: %v", err)
	}

	empty, _ := json.Marshal(config.Config{})
	if strings.Contains(string(empty), "gate_timeout_min") {
		t.Fatalf("пустое значение не должно попадать в JSON: %s", empty)
	}
	set, _ := json.Marshal(config.Config{GateTimeoutMin: 7})
	if !strings.Contains(string(set), `"gate_timeout_min":7`) {
		t.Fatalf("значение должно попасть в JSON: %s", set)
	}
}
