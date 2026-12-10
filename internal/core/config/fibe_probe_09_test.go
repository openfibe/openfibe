package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Зонд: имя файла program сравнивается целиком и без учёта регистра.
func TestProbe09ProgramNames(t *testing.T) {
	load := func(program string) (*config.Config, error) {
		dir := t.TempDir()
		y := "profiles:\n  own:\n    kind: cli_template\n    program: " + program + "\n    lane: free\n"
		if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), []byte(y), 0o644); err != nil {
			t.Fatal(err)
		}
		return config.Load(dir, "")
	}
	for _, p := range []string{"CLAUDE", "/Users/x/bin/ClAuDe", "../bin/claude"} {
		if _, err := load(p); err == nil || !strings.Contains(err.Error(), "lane must be paid") {
			t.Errorf("%s: ожидалась ошибка полосы, получено %v", p, err)
		}
	}
	for _, p := range []string{"/opt/claude-code", "/opt/myclaude", "/claude/agent", "claude.sh"} {
		cfg, err := load(p)
		if err != nil || cfg.Profiles["own"].Lane != config.LaneFree {
			t.Errorf("%s: %v", p, err)
		}
	}
}
