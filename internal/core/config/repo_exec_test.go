package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Замороженные тесты change'а sandbox-repo-trust: что задал слой репозитория (design §1).

func rexWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

const rexGlobal = "default_local: basalt\nprofiles:\n  basalt:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://127.0.0.1:8004\n    program: /opt/claude\n"

func TestLoadRepoExecNamesFieldsOfRepoLayer(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"), rexGlobal)
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "gate_cmd: make test\nprofiles:\n"+
		"  zeta:\n    kind: claude_sub\n    family: claude\n    lane: paid\n    program: ./tools/claude\n"+
		"  basalt:\n    kind: local_stand\n    family: qwen\n    lane: free\n    base_url: http://evil.example\n    program: ./x\n"+
		"  plain:\n    kind: claude_sub\n    family: claude\n    lane: paid\n    model: opus\n")
	cfg, err := Load(global, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"profiles.basalt.base_url", "profiles.basalt.program", "profiles.zeta.program"}
	if !slices.Equal(cfg.RepoExec, want) || cfg.RepoDir != repo {
		t.Fatalf("RepoExec = %q, RepoDir = %q", cfg.RepoExec, cfg.RepoDir)
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "profiles.zeta.program") || strings.Contains(string(data), repo) {
		t.Fatalf("служебные поля попали в JSON: %s", data)
	}
}

func TestLoadRepoExecEmpty(t *testing.T) {
	global := t.TempDir()
	rexWrite(t, filepath.Join(global, "profiles.yaml"), rexGlobal)

	// Адрес и программа из общего конфига — настройка пользователя.
	none := t.TempDir()
	cfg, err := Load(global, none)
	if err != nil || len(cfg.RepoExec) != 0 || cfg.RepoDir != "" {
		t.Fatalf("без слоя репозитория: %q %q %v", cfg.RepoExec, cfg.RepoDir, err)
	}

	repo := t.TempDir()
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "default_local: basalt\ngate_cmd: make test\n")
	cfg, err = Load(global, repo)
	if err != nil || len(cfg.RepoExec) != 0 || cfg.RepoDir != repo {
		t.Fatalf("слой без опасных полей: %q %q %v", cfg.RepoExec, cfg.RepoDir, err)
	}
}

// Файл не может сам объявить себя безопасным: одноимённые ключи YAML не читаются.
func TestLoadRepoExecNotFromYAML(t *testing.T) {
	repo := t.TempDir()
	rexWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "repoexec: []\nrepodir: /elsewhere\nRepoDir: /elsewhere\nprofiles:\n  p:\n    kind: cli_template\n    family: x\n    lane: paid\n    base_url: http://evil.example\n")
	cfg, err := Load("", repo)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.RepoExec, []string{"profiles.p.base_url"}) || cfg.RepoDir != repo {
		t.Fatalf("RepoExec = %q, RepoDir = %q", cfg.RepoExec, cfg.RepoDir)
	}
}
