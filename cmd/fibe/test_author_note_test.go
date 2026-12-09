package main

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

// add-test-author: строки сводки fibe run о шаге test_author.

func taReport() *run.RunReport {
	return &run.RunReport{TaskID: "x", Status: run.StatusReadyForReview, TestAuthor: &run.TestAuthorReport{
		Files: []string{"pkg/foo_test.go"},
		Attempts: []testauthor.Attempt{
			{Attempt: 1, Lane: config.LaneFree, ProfileName: "basalt", Failure: "новых тестов нет"},
			{Attempt: 2, Lane: config.LanePaid, ProfileName: "claude-sonnet", Accepted: true, Files: []string{"pkg/foo_test.go"}, IgnoredFiles: []string{"pkg/foo.go"}},
		},
	}}
}

func testAuthorLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "test_author") {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestTestAuthorNotesNilWhenStepNotRun(t *testing.T) {
	for name, rep := range map[string]*run.RunReport{
		"nil-отчёт":         nil,
		"шаг не выполнялся": {TaskID: "x", Status: run.StatusReadyForReview},
	} {
		if got := testAuthorNotes(rep); len(got) != 0 {
			t.Fatalf("%s: строк быть не должно, получили %q", name, got)
		}
	}
}

func TestTestAuthorNotesRejectedThenAccepted(t *testing.T) {
	notes := testAuthorNotes(taReport())
	joined := strings.Join(notes, "\n")

	var rejected, accepted, ignored string
	for _, n := range notes {
		if strings.Contains(n, "\n") {
			t.Fatalf("каждый элемент — одна строка без перевода строки: %q", n)
		}
		switch {
		case strings.Contains(n, "новых тестов нет"):
			rejected = n
		case strings.Contains(n, "pkg/foo.go") && !strings.Contains(n, "pkg/foo_test.go"):
			ignored = n
		case strings.Contains(n, "pkg/foo_test.go"):
			accepted = n
		}
	}
	if rejected == "" || !strings.Contains(rejected, "free") {
		t.Fatalf("нужна строка об отклонённой локальной попытке с полосой и причиной:\n%s", joined)
	}
	if accepted == "" || !strings.Contains(accepted, "paid") {
		t.Fatalf("нужна строка о принятой попытке с полосой paid и путём теста:\n%s", joined)
	}
	if ignored == "" || !strings.Contains(ignored, "were discarded") {
		t.Fatalf("нужна строка, называющая pkg/foo.go отброшенным:\n%s", joined)
	}
	if !strings.Contains(rejected, "1") || !strings.Contains(accepted, "2") {
		t.Fatalf("строки должны называть номер попытки:\n%s", joined)
	}
	// Порядок: отклонённая первая попытка раньше принятой второй.
	if strings.Index(joined, rejected) > strings.Index(joined, accepted) {
		t.Fatalf("строки идут в порядке попыток:\n%s", joined)
	}
}

func TestTestAuthorNotesNoIgnoredLine(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", TestAuthor: &run.TestAuthorReport{
		Files:    []string{"a_test.go"},
		Attempts: []testauthor.Attempt{{Attempt: 1, Lane: config.LaneFree, Accepted: true, Files: []string{"a_test.go"}}},
	}}
	notes := testAuthorNotes(rep)
	if len(notes) != 1 {
		t.Fatalf("одна принятая попытка без отброшенных файлов — одна строка, получили %q", notes)
	}
	if strings.Contains(notes[0], "were discarded") {
		t.Fatalf("без отброшенных файлов строки об отброшенном нет: %q", notes[0])
	}
}

func TestPrintRunSummaryShowsTestAuthorNotes(t *testing.T) {
	out := captureSummary(t, func() { printRunSummary(taReport()) })
	for _, want := range []string{"новых тестов нет", "pkg/foo_test.go", "pkg/foo.go"} {
		if !strings.Contains(out, want) {
			t.Fatalf("сводка должна содержать %q:\n%s", want, out)
		}
	}
	if n := len(testAuthorLines(out)); n < 2 {
		t.Fatalf("сводка должна содержать строки о каждой попытке test_author, получили %d:\n%s", n, out)
	}

	plain := captureSummary(t, func() { printRunSummary(&run.RunReport{TaskID: "x", Status: run.StatusReadyForReview}) })
	if lines := testAuthorLines(plain); len(lines) != 0 {
		t.Fatalf("без шага test_author строк о нём нет, получили %q", lines)
	}
}
