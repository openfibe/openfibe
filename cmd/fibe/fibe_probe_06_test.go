package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Зонд: unsavedReportNote пуст вне условий и точен внутри них.
func TestProbeUnsavedReportNoteConditions(t *testing.T) {
	saveErr := fmt.Errorf("a: %w", fmt.Errorf("%w: %w", run.ErrSaveArtifacts, errors.New("диск полон")))
	mk := func(st run.Status) *run.RunReport {
		return &run.RunReport{TaskID: "t", Status: st, PaidCalls: 3, MaxPaidCalls: 5, RunDir: filepath.Join("r", "t")}
	}
	if got := unsavedReportNote(nil, saveErr); got != "" {
		t.Fatalf("nil rep: %q", got)
	}
	if got := unsavedReportNote(mk(run.StatusJudgeUnavailable), nil); got != "" {
		t.Fatalf("nil err: %q", got)
	}
	if got := unsavedReportNote(mk(run.StatusJudgeUnavailable), errors.New("save run artifacts: text without the sentinel")); got != "" {
		t.Fatalf("ошибка без сентинела (только текст): %q", got)
	}
	want := "Warning: run artifacts were not saved completely. Actual paid calls: 3 of 5; check paid_calls in " + filepath.Join("r", "t", "report.json") + " before reselecting"
	got := unsavedReportNote(mk(run.StatusJudgeUnavailable), saveErr)
	if got != want {
		t.Fatalf("текст предупреждения:\n got %q\nwant %q", got, want)
	}
	if strings.Contains(got, "\n") {
		t.Fatalf("предупреждение — одна строка: %q", got)
	}
}
