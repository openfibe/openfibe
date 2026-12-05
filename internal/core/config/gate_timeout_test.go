package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeLayers пишет глобальный слой и слой репозитория; пустая строка — слоя нет.
func writeLayers(t *testing.T, globalYAML, repoYAML string) (globalDir, repoDir string) {
	t.Helper()
	globalDir = t.TempDir()
	repoDir = t.TempDir()
	if globalYAML != "" {
		if err := os.WriteFile(filepath.Join(globalDir, "profiles.yaml"), []byte(globalYAML), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if repoYAML != "" {
		if err := os.MkdirAll(filepath.Join(repoDir, ".fibe"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoDir, ".fibe", "profiles.yaml"), []byte(repoYAML), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return globalDir, repoDir
}

func TestGateTimeoutRepoLayerOverridesGlobal(t *testing.T) {
	g, r := writeLayers(t, "gate_timeout_min: 8\n", "gate_timeout_min: 12\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GateTimeoutMin != 12 {
		t.Fatalf("слой репозитория должен переопределить срок гейта: ожидали 12, получили %d", cfg.GateTimeoutMin)
	}
}

func TestGateTimeoutOnlyInGlobalLayer(t *testing.T) {
	g, r := writeLayers(t, "gate_timeout_min: 8\n", "gate_cmd: \"go test ./...\"\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GateTimeoutMin != 8 {
		t.Fatalf("ключ только в глобальном слое: ожидали 8, получили %d", cfg.GateTimeoutMin)
	}
}

func TestGateTimeoutZeroInRepoLayerKeepsGlobal(t *testing.T) {
	g, r := writeLayers(t, "gate_timeout_min: 8\n", "gate_timeout_min: 0\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GateTimeoutMin != 8 {
		t.Fatalf("0 в слое репозитория не должен сбрасывать глобальный срок: ожидали 8, получили %d", cfg.GateTimeoutMin)
	}
}

func TestGateTimeoutNegativeIsLoadError(t *testing.T) {
	cases := []struct {
		name         string
		global, repo string
		wantPathPart string
	}{
		{"глобальный слой", "gate_timeout_min: -5\n", "", "profiles.yaml"},
		{"слой репозитория", "", "gate_timeout_min: -5\n", filepath.Join(".fibe", "profiles.yaml")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, r := writeLayers(t, tc.global, tc.repo)
			_, err := Load(g, r)
			if err == nil {
				t.Fatalf("отрицательный gate_timeout_min должен быть ошибкой загрузки")
			}
			msg := err.Error()
			if !strings.Contains(msg, "gate_timeout_min") {
				t.Fatalf("ошибка должна называть ключ gate_timeout_min: %q", msg)
			}
			wantPath := filepath.Join(g, "profiles.yaml")
			if tc.repo != "" {
				wantPath = filepath.Join(r, ".fibe", "profiles.yaml")
			}
			if !strings.Contains(msg, wantPath) {
				t.Fatalf("ошибка должна называть файл слоя %s: %q", wantPath, msg)
			}
		})
	}
}

// Страховка: остальные ключи верхнего уровня по-прежнему переопределяются слоем репозитория.
func TestGateTimeoutDoesNotBreakTopLevelOverride(t *testing.T) {
	g, r := writeLayers(t,
		"gate_cmd: \"make test\"\ndefault_local: basalt\ngate_timeout_min: 8\n",
		"gate_cmd: \"go test ./...\"\ndefault_local: granite\n")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GateCmd != "go test ./..." || cfg.DefaultLocal != "granite" || cfg.GateTimeoutMin != 8 {
		t.Fatalf("неожиданная конфигурация: gate_cmd=%q default_local=%q gate_timeout_min=%d", cfg.GateCmd, cfg.DefaultLocal, cfg.GateTimeoutMin)
	}
}
