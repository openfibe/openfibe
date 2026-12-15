package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Спека chat-swarm «Сохранение набора», сценарий «Тот же набор в терминале»:
// набор, записанный приложением через config.Save, в терминале (fibe run без --gate)
// даёт гейтом сохранённую команду проверки.
func TestSavedToolchainIsGateInTerminal(t *testing.T) {
	repo := tcrRepo(t, map[string]string{"pom.xml": "<project/>\n", "src/test/java/ATest.java": "class ATest {}\n"})
	// Без набора fibe run отказывает.
	if err := resolveToolchain(context.Background(), &RunSpec{RepoRoot: repo}); err == nil {
		t.Fatal("набора нет, а запуск не отказал")
	}
	if err := os.MkdirAll(filepath.Join(repo, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := config.ReadFile(config.RepoPath(repo))
	if err != nil {
		t.Fatal(err)
	}
	edits := []config.Edit{
		{Key: []string{"toolchain"}, Value: map[string]any{"name": "custom", "check": "make check", "tests": []string{"src/test/**"}}},
		{Key: []string{"gate_timeout_min"}, Value: 15},
	}
	if _, err := config.Save("", repo, true, file.Version, edits); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load("", repo)
	if err != nil {
		t.Fatal(err)
	}
	spec := RunSpec{RepoRoot: repo, Config: cfg}
	if err := resolveToolchain(context.Background(), &spec); err != nil {
		t.Fatal(err)
	}
	if spec.GateCmd != "make check" || spec.Toolchain.Name != config.ToolchainCustom || cfg.GateTimeoutMin != 15 {
		t.Fatalf("гейт %q, набор %+v, срок %d", spec.GateCmd, spec.Toolchain, cfg.GateTimeoutMin)
	}
}
