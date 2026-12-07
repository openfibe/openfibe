package main

import (
	"bytes"
	"strings"
	"testing"
)

// Зонд: несколько лишних аргументов печатаются через пробел, код 2; без аргументов — 0.
func TestProbeSkillsExtraArgsListed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var out, errb bytes.Buffer
	code := cmdSkills([]string{"--repo", t.TempDir(), "альфа", "бета"}, &out, &errb)
	if code != 2 || !strings.Contains(errb.String(), "fibe skills: лишние аргументы: альфа бета") {
		t.Fatalf("код %d, stderr: %q", code, errb.String())
	}
	out.Reset()
	errb.Reset()
	code = cmdSkills([]string{"--repo", t.TempDir()}, &out, &errb)
	if code != 0 {
		t.Fatalf("без аргументов код 0, получили %d: %s", code, errb.String())
	}
}
