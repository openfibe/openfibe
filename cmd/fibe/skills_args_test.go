package main

import (
	"strings"
	"testing"
)

// fix-skills-minor: fibe skills не принимает позиционных аргументов.
func TestCmdSkillsExtraArg(t *testing.T) {
	scHome(t)
	code, _, stderr := scRun("--repo", t.TempDir(), "лишний")
	if code != 2 || !strings.Contains(stderr, "лишние аргументы") {
		t.Fatalf("позиционный аргумент — код 2 и «лишние аргументы», получили %d: %s", code, stderr)
	}
}
