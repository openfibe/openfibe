package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// add-test-author fix1: платная попытка test_author, завершившаяся системным сбоем
// шага, учитывается в paid_calls (в отчёте и в report.json).

func TestRunTaskTestAuthorSystemFailureCountsPaidAttempt(t *testing.T) {
	skipIfRoot(t)
	repoDir := initDemoRepo(t)
	// Остаток на месте рабочей копии ВТОРОЙ (платной) попытки, который нельзя удалить.
	sub := filepath.Join(repoDir, ".fibe", "wt", "ta-sys2-test-author2", "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	rec := &taRecorder{ta: writeNothing}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), taSpec(repoDir, "ta-sys2", SliderBalanced))
	if err == nil || !strings.Contains(err.Error(), "test_author") {
		t.Fatalf("системный сбой платной попытки — ошибка, называющая test_author, получили %v", err)
	}
	if rep == nil || rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали отчёт NEEDS_HUMAN, получили %+v", rep)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("начатая платная попытка учитывается и при системном сбое: paid_calls=%d", rep.PaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	if pc, _ := m["paid_calls"].(float64); pc != 1 {
		t.Fatalf("report.json: paid_calls=%v, ожидали 1", m["paid_calls"])
	}
	if n := len(taCalls(rec)); n != 1 {
		t.Fatalf("агент платной попытки не запускался (рабочая копия не создана), вызовов test_author: %d", n)
	}
	if n := len(candCalls(rec)); n != 0 {
		t.Fatalf("рой не запускается, кандидатов %d", n)
	}
}
