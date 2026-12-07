package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Зонд: journal_min_n читается из слоя без других ключей; отрицательное — ошибка с текстом.
func TestProbeJournalMinNOnlyKey(t *testing.T) {
	g := t.TempDir()
	if err := os.WriteFile(filepath.Join(g, "profiles.yaml"), []byte("journal_min_n: 25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(g, "")
	if err != nil || cfg.JournalMinN != 25 {
		t.Fatalf("%v %+v", err, cfg)
	}
	if err := os.WriteFile(filepath.Join(g, "profiles.yaml"), []byte("journal_min_n: -1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(g, ""); err == nil || !strings.Contains(err.Error(), "journal_min_n должен быть неотрицательным: -1") {
		t.Fatalf("%v", err)
	}
}
