package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// add-native-skills (ревью a0e1dd8): каталог доходит до запроса repair.
func TestRepairGetsSkillCatalog(t *testing.T) {
	repoDir := initDemoRepo(t)
	root := t.TempDir()
	skWrite(t, root, "net", "сеть")
	var (
		judgeCalls int32
		mu         sync.Mutex
		repairReqs []executor.ExecRequest
	)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return judgeAnswer("winner", "A"), nil
		}
		if strings.Contains(req.Prompt, "Findings of the previous check") {
			mu.Lock()
			repairReqs = append(repairReqs, req)
			mu.Unlock()
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(repairVariant), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	spec := uxSpec(repoDir, "sk-repair")
	spec.SkillRoots = []skills.Root{{Label: "global", Dir: root}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Repair == nil {
		t.Fatalf("подготовка: ожидали прогон с repair, получили rep=%+v err=%v", rep, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(repairReqs) == 0 {
		t.Fatal("нет запроса repair")
	}
	for _, req := range repairReqs {
		if len(req.Skills) != 1 || req.Skills[0].Name != "net" {
			t.Fatalf("каталог repair: %v", req.Skills)
		}
	}
}
