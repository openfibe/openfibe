package run

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// Зонд: сверка task.md идёт по СЫРЫМ байтам (до TrimSpace): дописанный перевод строки —
// несовпадение; пустая карта отключает сверку целиком.
func TestProbeSelectTaskMdRawBytes(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "probe-raw")
	p := filepath.Join(prev.RunDir, "task.md")
	csWrite(t, p, readFile(t, p)+"\n\n")

	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "probe-raw"))
	if !errors.Is(err, ErrArtifactMismatch) {
		t.Fatalf("пробельное изменение task.md должно ломать сверку: %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья вызван при несовпадении")
	}

	m := readReportMap(t, prev.RunDir)
	m["artifact_sha256"] = map[string]any{}
	writeReportMap(t, prev.RunDir, m)
	ex2 := &selectExec{answer: winnerB}
	if _, err := NewEngine(ex2, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "probe-raw")); err != nil {
		t.Fatalf("пустой блок — прежнее поведение без сверки: %v", err)
	}
	if ex2.judgeCalls != 1 {
		t.Fatalf("судья должен быть вызван один раз, вызовов %d", ex2.judgeCalls)
	}
}

// Зонд: --spec из одних пробелов считается пустым, текст берётся из task.md — и сверяется.
func TestProbeSelectWhitespaceSpecFallsBackToVerifiedTaskMd(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "probe-ws")
	csWrite(t, filepath.Join(prev.RunDir, "task.md"), "чужая задача")
	spec := selectSpec(repoDir, "probe-ws")
	spec.TaskPrompt = "  \n\t "
	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if !errors.Is(err, ErrArtifactMismatch) || ex.judgeCalls != 0 {
		t.Fatalf("ожидали отказ по task.md без вызова судьи: err=%v judge=%d", err, ex.judgeCalls)
	}
}
