package main

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
	"unicode"
)

// Проба: fibe report на пустом журнале и справка флагов — по-английски.
func TestProbe20ReportEmptyAndHelp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", home)
	dir := t.TempDir()
	if err := exec.Command("git", "-C", dir, "init", "-q").Run(); err != nil {
		t.Skip("git недоступен")
	}
	var o, e bytes.Buffer
	cmdReport([]string{"--repo", dir}, &o, &e)
	for _, r := range o.String() + e.String() {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Fatalf("кириллица в выводе: %q", o.String()+e.String())
		}
	}
	o.Reset()
	e.Reset()
	cmdReport([]string{"-h"}, &o, &e)
	for _, want := range []string{"git repository root (default: the current directory)", "aggregate rows of all repositories", "print the summary as JSON"} {
		if !strings.Contains(e.String(), want) {
			t.Errorf("нет %q в %q", want, e.String())
		}
	}
}
