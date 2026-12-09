package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
)

// Проба: таблица сравнения бенча — английские заголовки и итог, секунды с «s».
func TestProbe17BenchComparisonEnglish(t *testing.T) {
	v := 1.25
	var buf bytes.Buffer
	printComparison(&buf, &bench.Comparison{Checks: []bench.Check{{Metric: "pass_at_1", Baseline: &v, Current: &v, Status: "ok", Rule: "r"}}, OK: true})
	out := buf.String()
	for _, want := range []string{"common tasks: 0, baseline only: 0, current only: 0", "metric", "status", "baseline", "current", "rule", "result: no regression"} {
		if !strings.Contains(out, want) {
			t.Errorf("нет %q в %q", want, out)
		}
	}
	buf.Reset()
	printComparison(&buf, &bench.Comparison{})
	if !strings.Contains(buf.String(), "result: regression") || strings.Contains(buf.String(), "no regression") {
		t.Errorf("итог просадки: %q", buf.String())
	}
	if got := fmtSec(&v); got != "1.2s" && got != "1.3s" {
		t.Errorf("fmtSec = %q", got)
	}
	buf.Reset()
	printBenchSummary(&buf, bench.Summary{Tasks: 3, Errors: 1, PaidCalls: 7, MedianTaskSec: &v})
	for _, want := range []string{"tasks: 3, errors: 1", "candidates: 0, green: 0, dq: 0, timeouts: 0", "judge: 0/0 accepted", "probes: 0/0", "median task: 1.2", "paid calls: 7"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("нет %q в %q", want, buf.String())
		}
	}
}
