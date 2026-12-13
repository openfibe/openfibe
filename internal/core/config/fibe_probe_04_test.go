package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func probe04Write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Сортировка идёт по строкам целиком, а не по имени профиля; пустые значения и
// поля глобального слоя в список не попадают.
func TestProbeRepoExecSortedAsStringsAndSkipsEmpty(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	probe04Write(t, filepath.Join(global, "profiles.yaml"),
		"profiles:\n  g:\n    kind: cli_template\n    family: x\n    lane: paid\n    base_url: http://global.example\n    program: /opt/g\n")
	probe04Write(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "profiles:\n"+
		"  a:\n    kind: cli_template\n    family: x\n    lane: paid\n    base_url: http://a.example\n    program: ./a\n"+
		"  a-b:\n    kind: cli_template\n    family: x\n    lane: paid\n    program: ./ab\n"+
		"  g:\n    kind: cli_template\n    family: x\n    lane: paid\n    model: m\n"+
		"  empty:\n    kind: cli_template\n    family: x\n    lane: paid\n    base_url: \"\"\n    program: \"\"\n")
	cfg, err := config.Load(global, repo)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"profiles.a-b.program", "profiles.a.base_url", "profiles.a.program"}
	if !slices.Equal(cfg.RepoExec, want) {
		t.Fatalf("RepoExec = %q, ожидали %q", cfg.RepoExec, want)
	}
}
