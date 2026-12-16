package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Сценарий cli-run «Счёт вызовов не печатается»: событие run_usage не даёт
// в stderr ни строки, ни пустой строки.
func TestRunUsageNotPrinted(t *testing.T) {
	var buf bytes.Buffer
	print := printEventProgressTo(&buf)
	ts := time.Date(2026, 12, 16, 21, 5, 7, 0, time.Local)
	print(run.Event{Time: ts, Kind: run.EventRunUsage, Usage: run.Usage{
		Paid: run.Spend{Calls: 3, InputTokens: 412_000, OutputTokens: 18_000},
		Free: run.Spend{Calls: 7, InputTokens: 9_000, OutputTokens: 400},
	}})
	if buf.Len() != 0 {
		t.Fatalf("напечатано %q", buf.String())
	}
	print(run.Event{Time: ts, Kind: run.EventStageStart, Stage: run.StageJudge})
	if buf.String() != "[21:05:07] step: judge\n" {
		t.Fatalf("строка шага: %q", buf.String())
	}
}
