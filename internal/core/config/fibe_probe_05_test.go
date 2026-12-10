package config

import (
	"strings"
	"testing"
)

// Зонд: незнакомый вид запускает claude — free запрещён, без lane получается paid.
func TestProbe05UnknownKindIsPaid(t *testing.T) {
	cfg, err := loadGlobal(t, "profiles:\n  odd:\n    kind: weird\n  none:\n    kind: claude_sub\n")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Profiles["odd"].Lane != LanePaid || cfg.Profiles["none"].Lane != LanePaid {
		t.Errorf("полосы: %q %q", cfg.Profiles["odd"].Lane, cfg.Profiles["none"].Lane)
	}
	_, err = loadGlobal(t, "profiles:\n  odd:\n    kind: weird\n    lane: free\n")
	if err == nil || !strings.Contains(err.Error(), "lane must be paid") || !strings.Contains(err.Error(), "weird") {
		t.Fatalf("ошибка: %v", err)
	}
}
