package run

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-run-checksums: новые символы — ErrArtifactMismatch, RunReport.ArtifactSHA256 и
// перестройка сумм патчей в saveArtifacts.

func TestSelectTaskMismatchIsErrArtifactMismatch(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "cs-sentinel")
	csWrite(t, filepath.Join(prev.RunDir, "c2.patch"), staleMarker)
	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "cs-sentinel"))
	if !errors.Is(err, ErrArtifactMismatch) {
		t.Fatalf("несовпадение суммы — ErrArtifactMismatch, получили %v", err)
	}
}

// Повторное сохранение перестраивает суммы патчей: ключ кандидата, которого больше нет
// в Candidates, и repair1.patch без repair-кандидата не остаются; сумма task.md сохраняется.
func TestSaveArtifactsRebuildsPatchSums(t *testing.T) {
	runDir := t.TempDir()
	taskSum := csSum("текст задачи")
	rep := &RunReport{
		TaskID: "cs-rebuild",
		RunDir: runDir,
		ArtifactSHA256: map[string]string{
			"task.md":       taskSum,
			"c9.patch":      csSum("старый кандидат"),
			"repair1.patch": csSum("старый repair"),
		},
		Candidates: []swarm.CandidateResult{{Index: 1, Patch: "patch-1"}},
	}
	if err := saveArtifacts(rep); err != nil {
		t.Fatalf("saveArtifacts: %v", err)
	}
	sums := csSums(t, runDir)
	if len(sums) != 2 || sums["task.md"] != taskSum || sums["c1.patch"] != csSum("patch-1") {
		t.Fatalf("после сохранения ожидали ровно task.md (прежняя сумма) и c1.patch, получили %v", sums)
	}
	if rep.ArtifactSHA256["c1.patch"] != csSum("patch-1") {
		t.Fatalf("суммы должны быть и в отчёте в памяти: %v", rep.ArtifactSHA256)
	}
}
