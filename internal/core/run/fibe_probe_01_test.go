package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: fibe select не создаёт и не меняет сырые артефакты, пишет judge.json в каталог прогона.
func TestProbeSelectTaskKeepsRawArtifactsAndWritesJudge(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "probe-raw")
	raw := filepath.Join(prev.RunDir, "c1.raw.json")
	if err := os.WriteFile(raw, []byte("SENTINEL"), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "probe-raw"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s", rep.Status)
	}
	b, err := os.ReadFile(raw)
	if err != nil || string(b) != "SENTINEL" {
		t.Fatalf("c1.raw.json изменён: %q err=%v", b, err)
	}
	if _, err := os.Stat(filepath.Join(prev.RunDir, "judge.json")); err != nil {
		t.Fatalf("judge.json должен быть записан: %v", err)
	}
	if _, err := os.Stat(filepath.Join(prev.RunDir, "repair1.patch")); !os.IsNotExist(err) {
		t.Fatalf("repair1.patch не должен появляться (err=%v)", err)
	}
}
