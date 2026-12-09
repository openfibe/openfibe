package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-sandbox: раздел sandbox только в общем конфиге (design §9).

const csbxProfiles = `default_local: stand
default_paid: claude-sonnet
profiles:
  stand:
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

func csbxWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSandboxConfigGlobal(t *testing.T) {
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles+"sandbox:\n  runtime: podman\n  image: golang:1.27\n")
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Sandbox.Runtime != "podman" || cfg.Sandbox.Image != "golang:1.27" {
		t.Fatalf("sandbox: %+v", cfg.Sandbox)
	}
}

func TestSandboxConfigAbsent(t *testing.T) {
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles)
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Sandbox != (SandboxConfig{}) {
		t.Fatalf("sandbox без раздела: %+v", cfg.Sandbox)
	}
}

func TestSandboxConfigRepoLayerRejected(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles)
	repoCfg := filepath.Join(repo, ".fibe", "profiles.yaml")
	csbxWrite(t, repoCfg, "sandbox:\n  image: evil:latest\n")
	_, err := Load(global, repo)
	if err == nil {
		t.Fatal("sandbox в конфиге репозитория должен давать ошибку")
	}
	if !strings.Contains(err.Error(), "sandbox") || !strings.Contains(err.Error(), repoCfg) {
		t.Fatalf("ошибка должна называть sandbox и файл: %v", err)
	}
}

func TestSandboxConfigRepoRuntimeRejected(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles+"sandbox:\n  image: golang:1.27\n")
	repoCfg := filepath.Join(repo, ".fibe", "profiles.yaml")
	csbxWrite(t, repoCfg, "sandbox:\n  runtime: podman\n")
	_, err := Load(global, repo)
	if err == nil || !strings.Contains(err.Error(), "sandbox") || !strings.Contains(err.Error(), repoCfg) {
		t.Fatalf("одно поле sandbox в конфиге репозитория — уже ошибка с именем файла: %v", err)
	}
}

func TestSandboxConfigRepoEmptySectionAllowed(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles+"sandbox:\n  runtime: docker\n  image: golang:1.27\n")
	csbxWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "gate_timeout_min: 7\nsandbox: {}\n")
	cfg, err := Load(global, repo)
	if err != nil {
		t.Fatalf("пустой раздел sandbox в конфиге репозитория — не ошибка: %v", err)
	}
	if cfg.Sandbox.Runtime != "docker" || cfg.Sandbox.Image != "golang:1.27" {
		t.Fatalf("значения общего конфига должны сохраниться: %+v", cfg.Sandbox)
	}
	if cfg.GateTimeoutMin != 7 {
		t.Fatalf("остальные ключи конфига репозитория должны действовать: %d", cfg.GateTimeoutMin)
	}
}

func TestSandboxConfigUnknownRuntime(t *testing.T) {
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), csbxProfiles+"sandbox:\n  runtime: lxc\n  image: golang:1.27\n")
	_, err := Load(global, "")
	if err == nil || !strings.Contains(err.Error(), "sandbox.runtime") {
		t.Fatalf("неизвестный рантайм: %v", err)
	}
}
