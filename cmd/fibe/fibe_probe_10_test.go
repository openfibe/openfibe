package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

// Принятая попытка с несколькими файлами и отброшенными правками: форматы строк.
func TestProbeTestAuthorNotesFormats(t *testing.T) {
	rep := &run.RunReport{TestAuthor: &run.TestAuthorReport{Attempts: []testauthor.Attempt{{
		Attempt: 1, Lane: config.LaneFree, Accepted: true,
		Files:        []string{"a_test.go", "testdata/x.txt"},
		IgnoredFiles: []string{"calc.go", "go.mod"},
	}}}}
	notes := testAuthorNotes(rep)
	if len(notes) != 2 {
		t.Fatalf("ожидали 2 строки, получили %q", notes)
	}
	if want := "test_author (free, attempt 1): tests a_test.go, testdata/x.txt"; notes[0] != want {
		t.Fatalf("строка %q, ожидали %q", notes[0], want)
	}
	if !strings.HasPrefix(notes[1], "Changes by test_author outside the new tests were discarded: ") ||
		!strings.Contains(notes[1], "calc.go") || !strings.Contains(notes[1], "go.mod") {
		t.Fatalf("строка об отброшенных: %q", notes[1])
	}
}
