package run

import (
	"strings"
	"testing"
	"unicode"
)

// Зонд: при приёме платного отчёт хранит полный список кандидатов, Summary пригоден пользователю, paid_calls не растёт.
func TestProbePaidAcceptedReportShape(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: qcfTamper, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A")}
	rep, repoDir := qcfRun(t, e, "pr22-shape", nil)
	qcfPaidWon(t, e, rep, repoDir, "pr22-shape")
	if len(rep.Candidates) != 3 {
		t.Fatalf("report.Candidates должен остаться полным: %d", len(rep.Candidates))
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("paid_calls=%d", rep.PaidCalls)
	}
	s := rep.Judge.Summary
	if s == "" || strings.HasSuffix(s, ".") || unicode.IsUpper([]rune(s)[0]) {
		t.Fatalf("Summary: %q", s)
	}
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			t.Fatalf("Summary не английский: %q", s)
		}
	}
	if len(e.judgePrompts) != 0 {
		t.Fatalf("локальные дисквалифицированы, судья не нужен: %d", len(e.judgePrompts))
	}
}
