package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

// Проба: fibe skills на пустом репозитории и справка флагов — по-английски.
func TestProbe19SkillsEmptyAndHelp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := exec.Command("git", "-C", dir, "init", "-q").Run(); err != nil {
		t.Skip("git недоступен")
	}
	var o, e bytes.Buffer
	if code := cmdSkills([]string{"--repo", dir}, &o, &e); code != 0 {
		t.Fatalf("код %d: %s", code, e.String())
	}
	if !strings.Contains(o.String(), "No skills found. Roots: ") {
		t.Errorf("вывод: %q", o.String())
	}
	o.Reset()
	e.Reset()
	cmdSkills([]string{"-h"}, &o, &e)
	for _, want := range []string{"git repository root", "print the skill catalog as JSON"} {
		if !strings.Contains(e.String(), want) {
			t.Errorf("нет %q в %q", want, e.String())
		}
	}
}
