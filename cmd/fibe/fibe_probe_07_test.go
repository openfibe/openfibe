package main

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Зонд: writeSelectHint печатает ровно «предупреждение + подсказка», либо ровно подсказку, либо ничего.
func TestProbeWriteSelectHintExactOutput(t *testing.T) {
	saveErr := fmt.Errorf("%w: %w", run.ErrSaveArtifacts, errors.New("x"))
	rep := &run.RunReport{TaskID: "t1", Status: run.StatusJudgeUnavailable, JudgeUnavailable: "лимит", PaidCalls: 1, MaxPaidCalls: 2, RunDir: "d"}
	note := unsavedReportNote(rep, saveErr)
	if note == "" {
		t.Fatal("предупреждение не должно быть пустым")
	}
	var b bytes.Buffer
	writeSelectHint(&b, rep, saveErr)
	if want := note + "\n" + selectHint(rep) + "\n"; b.String() != want {
		t.Fatalf("got %q want %q", b.String(), want)
	}
	b.Reset()
	writeSelectHint(&b, rep, nil)
	if want := selectHint(rep) + "\n"; b.String() != want {
		t.Fatalf("без ошибки: got %q want %q", b.String(), want)
	}
	// Нет подсказки (nil-отчёт) — ничего, даже при сбое сохранения.
	b.Reset()
	writeSelectHint(&b, nil, saveErr)
	if b.Len() != 0 {
		t.Fatalf("ожидали пустой вывод, получили %q", b.String())
	}
}
