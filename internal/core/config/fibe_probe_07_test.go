package config

import (
	"strings"
	"testing"
)

// Зонд: порядок проверок, точный текст ошибок, своя программа как default_local.
func TestProbe07ErrorOrderAndText(t *testing.T) {
	_, err := loadGlobal(t, "profiles:\n  p:\n    kind: claude_sub\n    lane: free\n    executor: bogus\n")
	if err == nil || !strings.Contains(err.Error(), "unknown executor") {
		t.Fatalf("executor должен проверяться первым: %v", err)
	}
	_, err = loadGlobal(t, "profiles:\n  p:\n    kind: local_stand\n    lane: nope\n")
	if err == nil || !strings.Contains(err.Error(), `profile p: unknown lane "nope" (allowed: free, paid)`) {
		t.Fatalf("текст неизвестной полосы: %v", err)
	}
	_, err = loadGlobal(t, "profiles:\n  p:\n    kind: claude_sub\n    lane: free\n")
	if err == nil || !strings.Contains(err.Error(), `profile p: kind "claude_sub" runs the claude CLI on your paid account, lane must be paid`) {
		t.Fatalf("текст платной полосы: %v", err)
	}
	_, err = loadGlobal(t, "default_local: p\nprofiles:\n  p:\n    kind: claude_sub\n")
	if err == nil || !strings.Contains(err.Error(), "default_local p is in the paid lane, the local lane must be free") {
		t.Fatalf("текст default_local: %v", err)
	}
	cfg, err := loadGlobal(t, "default_local: own\nprofiles:\n  own:\n    kind: cli_template\n    program: /opt/a\n    lane: free\n")
	if err != nil || cfg.DefaultLocal != "own" {
		t.Fatalf("своя программа как default_local: %v", err)
	}
}
