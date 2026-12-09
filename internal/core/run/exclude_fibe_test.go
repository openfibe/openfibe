package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а exclude-fibe-dir: прогон и планирование оставляют каталог
// .fibe/ исключённым из учёта git. Хелпер — с префиксом xfr.

// xfrAssertExcluded проверяет строку «.fibe/» в info/exclude и чистый git status по .fibe.
func xfrAssertExcluded(t *testing.T, repoDir string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoDir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatalf("чтение info/exclude: %v", err)
	}
	n := 0
	for _, l := range strings.Split(string(raw), "\n") {
		if l == ".fibe/" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("строк .fibe/ в info/exclude: %d, ожидали 1:\n%s", n, raw)
	}
	cmd := exec.Command("git", "status", "--porcelain")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v\n%s", err, out)
	}
	if strings.Contains(string(out), ".fibe") {
		t.Fatalf("git status показывает .fibe:\n%s", out)
	}
}

func TestRunLeavesFibeDirExcluded(t *testing.T) {
	repoDir := initDemoRepo(t)
	rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), uxSpec(repoDir, "xf-run"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if _, sErr := os.Stat(filepath.Join(rep.RunDir, "report.json")); sErr != nil {
		t.Fatalf("каталог прогона должен существовать: %v", sErr)
	}
	xfrAssertExcluded(t, repoDir)
}

func TestPlanTaskLeavesFibeDirExcluded(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	if _, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "xf-plan")); err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if _, sErr := os.Stat(plFile(repoDir, "xf-plan")); sErr != nil {
		t.Fatalf("файл плана должен существовать: %v", sErr)
	}
	xfrAssertExcluded(t, repoDir)
}
