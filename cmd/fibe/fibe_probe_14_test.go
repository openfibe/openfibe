package main

import (
	"flag"
	"io"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

// Проба: parseSelectArgs, probeTamperNote, testAuthorNotes — точные английские строки.
func TestProbe14ArgsAndNotes(t *testing.T) {
	newFS := func() *flag.FlagSet {
		fs := flag.NewFlagSet("select", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.String("id", "", "")
		return fs
	}
	_, err := parseSelectArgs(newFS(), []string{"a", "b", "c"})
	if err == nil || err.Error() != "extra arguments: b c" {
		t.Errorf("positional extras: got %v", err)
	}
	_, err = parseSelectArgs(newFS(), []string{"--id", "x", "a"})
	if err == nil || err.Error() != "extra arguments: a" {
		t.Errorf("id+positional: got %v", err)
	}

	rep := &run.RunReport{Probes: &selector.ProbeMatrix{TamperedFiles: []string{"a_test.go", "b_test.go"}}}
	if got, want := probeTamperNote(rep), "Changes by probe_author in base files were ignored: a_test.go, b_test.go"; got != want {
		t.Errorf("probeTamperNote: got %q, want %q", got, want)
	}

	rep = &run.RunReport{TestAuthor: &run.TestAuthorReport{Attempts: []testauthor.Attempt{
		{Lane: "local", Attempt: 1, Accepted: true, Files: []string{"x_test.go", "y_test.go"}, IgnoredFiles: []string{"z.go"}},
		{Lane: "paid", Attempt: 2, Failure: "boom"},
	}}}
	want := []string{
		"test_author (local, attempt 1): tests x_test.go, y_test.go",
		"Changes by test_author outside the new tests were discarded: z.go",
		"test_author (paid, attempt 2) rejected: boom",
	}
	got := testAuthorNotes(rep)
	if len(got) != len(want) {
		t.Fatalf("testAuthorNotes: got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("note %d: got %q, want %q", i, got[i], want[i])
		}
	}
}
