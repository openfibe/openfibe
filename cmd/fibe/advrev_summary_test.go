package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Сценарий «Текстовая сводка» (advisory-reviewers).
func TestAdvRevSummary(t *testing.T) {
	rep := &run.RunReport{TaskID: "x", Status: run.StatusReadyForReview, Reviews: []review.Review{
		{Profile: "glm", State: review.StateDone, Verdict: review.VerdictConcerns, Summary: "check\nit",
			Findings: []review.Finding{{Severity: "high", File: "calc.go", Line: 12, Text: "may\noverflow"}, {Severity: "low", Text: "naming"}}},
		{Profile: "gemini", State: review.StateSkipped, Reason: "paid call budget exhausted"},
	}}
	out := captureSummary(t, func() { printRunSummary(rep) })
	for _, want := range []string{
		"Reviewer glm (no veto): concerns: check it\n", "  [high] calc.go:12: may overflow\n", "  [low] naming\n",
		"Reviewer gemini (no veto): skipped: paid call budget exhausted\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %q в\n%s", want, out)
		}
	}
	rep.Reviews = nil
	if out := captureSummary(t, func() { printRunSummary(rep) }); strings.Contains(out, "Reviewer") {
		t.Errorf("ревьюеров не было:\n%s", out)
	}
}

// Без домашнего каталога хранилища нет: файл ключей не ищется в текущем каталоге.
func TestAdvRevKeysNeedGlobalDir(t *testing.T) {
	if reviewerKeys("", errors.New("no home")) != nil || reviewerKeys("", nil) != nil {
		t.Fatal("хранилище ключей без каталога конфигурации")
	}
	if reviewerKeys(t.TempDir(), nil) == nil {
		t.Fatal("хранилища ключей нет")
	}
}

// Ход ревьюеров в терминале: начало и итог каждого одной строкой.
func TestAdvRevEventLines(t *testing.T) {
	for want, ev := range map[string]run.Event{
		"reviewer 1 [glm] start":          {Kind: run.EventReviewStart, Index: 1, Reviewer: "glm"},
		"reviewer 1 [glm] done: concerns": {Kind: run.EventReviewDone, Index: 1, Review: &review.Review{Profile: "glm", State: review.StateDone, Verdict: review.VerdictConcerns}},
		"reviewer 2 [gemini] skipped":     {Kind: run.EventReviewDone, Index: 2, Review: &review.Review{Profile: "gemini", State: review.StateSkipped}},
	} {
		if got := formatEvent(ev); !strings.HasSuffix(got, "] "+want) {
			t.Errorf("%q, нужно %q", got, want)
		}
	}
}
