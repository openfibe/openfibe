package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: шаг зондов отработал, но probe_author ничего не написал — старый каталог probes удаляется.
func TestProbeKeepFilesEmptyProbeStepClearsOldDir(t *testing.T) {
	repoDir := initDemoRepo(t)
	stale := filepath.Join(repoDir, ".fibe", "runs", "kp-empty", "probes", "old", "fibe_probe_99_test.go")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("прошлый прогон"), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "A"), nil
		}
		if !isProbeCall(req) {
			writeFix(req)
		}
		return executor.ExecResult{}, nil
	}}
	spec := uxSpec(repoDir, "kp-empty")
	spec.ForceProbes = true
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	if got := kpFiles(t, rep.RunDir); len(got) != 0 {
		t.Errorf("старые файлы probes должны быть удалены, остались: %v", got)
	}
}
