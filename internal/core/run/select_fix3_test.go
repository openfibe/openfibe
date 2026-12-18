package run

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Тесты на находки третьего ревью (голова 9dc0ad8): change improve-ux-and-resilience, задача 9.1.

// Некорректный ответ доступного судьи в fibe select — ошибка выполнения и NEEDS_HUMAN, как в RunTask,
// а не JUDGE_UNAVAILABLE со старой причиной: оплаченный ответ не должен вести к повторным платным вызовам.
func TestSelectTaskMalformedJudgeAnswerIsNeedsHuman(t *testing.T) {
	t.Parallel()
	cases := map[string]executor.ExecResult{
		"не JSON":             {ExitCode: 0, ResultText: "это не JSON"},
		"неизвестная метка":   judgeAnswer("winner", "Z"),
		"неизвестный вердикт": {StructuredOutput: []byte(`{"verdict":"maybe","winner":"","candidates":[],"summary":"не знаю"}`)},
	}
	for name, answer := range cases {
		answer := answer
		t.Run(name, func(t *testing.T) {
			repoDir := initDemoRepo(t)
			prev := runJudgeUnavailable(t, repoDir, "sel-bad")

			ex := &selectExec{answer: func() executor.ExecResult { return answer }}
			_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-bad"))
			if err == nil {
				t.Fatalf("некорректный ответ доступного судьи должен быть ошибкой выполнения")
			}
			if ex.judgeCalls != 1 {
				t.Fatalf("ожидали ровно 1 вызов судьи, получили %d", ex.judgeCalls)
			}

			m := readReportMap(t, prev.RunDir)
			if m["status"] != "NEEDS_HUMAN" {
				t.Fatalf("report.json: ожидали status=NEEDS_HUMAN, получили %v", m["status"])
			}
			if s, _ := m["judge_unavailable"].(string); s != "" {
				t.Fatalf("report.json: judge_unavailable должен быть пуст после ответа судьи, получили %q", s)
			}
			if s, _ := m["error"].(string); strings.TrimSpace(s) == "" {
				t.Fatalf("report.json: error должен содержать текст ошибки")
			}
			if v, _ := m["paid_calls"].(float64); int(v) != prev.PaidCalls+1 {
				t.Fatalf("ответ судьи учитывается в paid_calls: было %d, стало %v", prev.PaidCalls, m["paid_calls"])
			}

			again := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
			if _, err := NewEngine(again, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-bad")); err == nil || !strings.Contains(err.Error(), "NEEDS_HUMAN") {
				t.Fatalf("повторный fibe select должен отказывать по статусу NEEDS_HUMAN, получили %v", err)
			}
			if again.judgeCalls != 0 {
				t.Fatalf("повторный fibe select не должен вызывать судью")
			}
		})
	}
}

// Дисквалифицированный repair-кандидат: ошибка с упоминанием repair до вызова судьи.
func TestSelectTaskRejectsDisqualifiedRepair(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runRepairJudgeUnavailable(t, repoDir, "sel-dqrep")
	m := readReportMap(t, prev.RunDir)
	repair, _ := m["repair"].(map[string]any)
	if repair == nil {
		t.Fatalf("подготовка: в report.json нет repair")
	}
	repair["dq"] = "DQ_TEST_TAMPERED"
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-dqrep"))
	if err == nil || !strings.Contains(err.Error(), "repair") {
		t.Fatalf("ожидали ошибку с упоминанием repair, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}
