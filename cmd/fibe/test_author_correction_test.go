package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

func TestCorrectionNotes(t *testing.T) {
	r := taReport()
	r.TestAuthor.Errors = []testauthor.Diagnostic{{File: "a_test.go", Line: 10, Message: "missing return"}}
	a := &r.TestAuthor.Attempts[1]
	a.Fix = true
	r.Error = "test_author: broken a_test.go:15: second"
	notes := strings.Join(testAuthorNotes(r), "\n")
	if !strings.Contains(notes, "a_test.go:10") || !strings.Contains(notes, "a_test.go:15") || strings.Contains(notes, "fixed ") {
		t.Fatal(notes)
	}
	a.Accepted = false
	a.Failure = "removed a check"
	if !strings.Contains(strings.Join(testAuthorNotes(r), "\n"), a.Failure) {
		t.Fatal("no failure")
	}
}

func TestNamedAuthorFirstAttempt(t *testing.T) {
	rep := taReport()
	rep.Mode = &config.Mode{TestAuthor: "terra"}
	rep.TestAuthor.Attempts = []testauthor.Attempt{{Attempt: 1, Lane: config.LanePaid, ProfileName: "terra", Accepted: true, Files: rep.TestAuthor.Files}}
	notes := testAuthorNotes(rep)
	if len(notes) != 1 || !strings.Contains(notes[0], "terra") {
		t.Fatal(notes)
	}
}
