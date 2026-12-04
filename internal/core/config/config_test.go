package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadLayeredOverride(t *testing.T) {
	globalDir := t.TempDir()
	repoDir := t.TempDir()

	globalYAML := `
default_local: basalt
default_paid: claude-sonnet
profiles:
  basalt:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:8004
    models:
      qwen/qwen4-35b-a3b:
        family: qwen
        optimal_jobs: 3
  claude-sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    model: sonnet
`
	if err := os.WriteFile(filepath.Join(globalDir, "profiles.yaml"), []byte(globalYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	repoFibeDir := filepath.Join(repoDir, ".fibe")
	if err := os.MkdirAll(repoFibeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	repoYAML := `
gate_cmd: "go test ./..."
profiles:
  basalt:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:9004
    models:
      qwen/qwen4-35b-a3b:
        family: qwen
        optimal_jobs: 2
`
	if err := os.WriteFile(filepath.Join(repoFibeDir, "profiles.yaml"), []byte(repoYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(globalDir, repoDir)
	if err != nil {
		t.Fatalf("Load вернул ошибку: %v", err)
	}

	if cfg.GateCmd != "go test ./..." {
		t.Fatalf("ожидали gate_cmd из репо, получили %q", cfg.GateCmd)
	}
	if cfg.DefaultPaid != "claude-sonnet" {
		t.Fatalf("ожидали default_paid из глобального слоя, получили %q", cfg.DefaultPaid)
	}
	if _, ok := cfg.Profiles["claude-sonnet"]; !ok {
		t.Fatalf("профиль claude-sonnet из глобального слоя должен сохраниться")
	}
	basalt, ok := cfg.Profiles["basalt"]
	if !ok {
		t.Fatalf("профиль basalt не найден")
	}
	if basalt.BaseURL != "http://127.0.0.1:9004" {
		t.Fatalf("репо-слой должен переопределить base_url, получили %q", basalt.BaseURL)
	}
	if basalt.Models["qwen/qwen4-35b-a3b"].OptimalJobs != 2 {
		t.Fatalf("репо-слой должен переопределить optimal_jobs=2, получили %d", basalt.Models["qwen/qwen4-35b-a3b"].OptimalJobs)
	}
	if !cfg.ShouldKeepProbes() {
		t.Fatalf("по умолчанию ShouldKeepProbes должен быть true")
	}
}

func TestLoadMissingGlobalFile(t *testing.T) {
	missingGlobal := filepath.Join(t.TempDir(), "does-not-exist")
	repoDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repoDir, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	repoYAML := `
keep_probes: false
profiles:
  claude-sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    model: sonnet
`
	if err := os.WriteFile(filepath.Join(repoDir, ".fibe", "profiles.yaml"), []byte(repoYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(missingGlobal, repoDir)
	if err != nil {
		t.Fatalf("отсутствие глобального файла не должно давать ошибку: %v", err)
	}
	if len(cfg.Profiles) != 1 || cfg.Profiles["claude-sonnet"].Model != "sonnet" {
		t.Fatalf("неожиданные профили: %+v", cfg.Profiles)
	}
	if cfg.ShouldKeepProbes() {
		t.Fatalf("keep_probes: false должен отключать сохранение зондов")
	}
}
