package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// probe_author ответил, но оставил в рабочей копии вложенный git-репозиторий без коммитов:
// перечень изменений составить нельзя. Прогон не обрывается — выбор идёт без зондов.
func TestRunTaskProbeProcessingFailureContinuesWithoutProbes(t *testing.T) {
	repoDir := initDemoRepo(t)
	var probeCalls int
	var judgePrompt string
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isProbeCall(req) {
			probeCalls++
			cmd := exec.Command("git", "init", "-q", "nested")
			cmd.Dir = req.WorkDir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("git init nested: %v\n%s", err, out)
			}
			probe := "package demo\n\nimport \"testing\"\n\nfunc TestProbeZero(t *testing.T) {\n\tif Add(0, 0) != 0 {\n\t\tt.Fatal(\"zero\")\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"), []byte(probe), 0o644); err != nil {
				t.Errorf("запись зонда: %v", err)
			}
			return executor.ExecResult{ExitCode: 0}, nil
		}
		if isJudgeCall(req) {
			judgePrompt = req.Prompt
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	spec := uxSpec(repoDir, "pf-1")
	spec.ForceProbes = true
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("ошибка обработки зондов не должна обрывать прогон: %v", err)
	}
	if probeCalls != 1 {
		t.Fatalf("ожидали 1 вызов probe_author, получили %d", probeCalls)
	}
	if rep.Status != StatusReadyForReview || rep.Branch != "fibe/pf-1" || rep.WinnerIndex != 2 {
		t.Fatalf("задача должна завершиться по вердикту судьи: status=%s branch=%s winner=%d error=%q", rep.Status, rep.Branch, rep.WinnerIndex, rep.Error)
	}
	if rep.BranchCommits != 1 {
		t.Fatalf("без зондов ветка должна состоять из одного коммита, получили %d", rep.BranchCommits)
	}
	if rep.Probes != nil {
		t.Fatalf("матрица зондов должна отсутствовать при ошибке их обработки")
	}
	if strings.TrimSpace(rep.ProbesUnavailable) == "" {
		t.Fatalf("ProbesUnavailable должен содержать текст ошибки обработки зондов")
	}
	if rep.Error != "" {
		t.Fatalf("ошибка обработки зондов не должна попадать в поле Error успешного прогона, получили %q", rep.Error)
	}
	if strings.Contains(judgePrompt, "тестов-зондов") {
		t.Fatalf("судья не должен получать матрицу зондов при ошибке их обработки")
	}
	if rep.PaidCalls != 2 {
		t.Fatalf("ожидали PaidCalls=2 (зонды + судья), получили %d", rep.PaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	if s, _ := m["probes_unavailable"].(string); strings.TrimSpace(s) == "" {
		t.Fatalf("report.json: probes_unavailable должен быть заполнен, получили %v", m["probes_unavailable"])
	}
	if _, ok := m["probes"]; ok {
		t.Fatalf("report.json: матрицы зондов быть не должно, получили %v", m["probes"])
	}
}
