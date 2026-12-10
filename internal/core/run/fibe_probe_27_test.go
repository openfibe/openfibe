package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: probes — символическая ссылка прошлого прогона. Заменяется целиком, цель не раскрывается и не трогается.
func TestProbeKeepFilesReplacesSymlinkedProbesDir(t *testing.T) {
	repoDir := initDemoRepo(t)
	outside := t.TempDir()
	sentinel := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("не трогать"), 0o644); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(repoDir, ".fibe", "runs", "kp-link")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(runDir, "probes")); err != nil {
		t.Skip("symlink недоступен:", err)
	}
	spec := uxSpec(repoDir, "kp-link")
	spec.ForceProbes = true
	rep, err := NewEngine(kpExec(t, func() executor.ExecResult { return judgeAnswer("winner", "A") }), uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "не трогать" {
		t.Errorf("цель ссылки изменена: %q %v", b, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Errorf("в цель ссылки что-то записано: %v", entries)
	}
	if fi, err := os.Lstat(filepath.Join(rep.RunDir, "probes")); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		t.Errorf("probes должен быть настоящим каталогом: %v %v", fi, err)
	}
	kpCheck(t, rep.RunDir)
}
