package swarm

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
)

func TestLensesForPriority(t *testing.T) {
	want := []Lens{"surgical", "contract", "boundary", "simplicity", "reliability", "security", "architecture", "performance", "surgical"}
	for n := 1; n <= len(want); n++ {
		if got := LensesFor(n); !slices.Equal(got, want[:n]) {
			t.Errorf("LensesFor(%d) = %v, want %v", n, got, want[:n])
		}
	}
}

// Спека message-language, сценарий «Русская задача не переводится»: текст задачи уходит
// кандидату дословно, собственный текст fibe (ракурс) — английский.
func TestEnglishAngleRussianTask(t *testing.T) {
	repo, baseSHA, manifest := initSwarmRepo(t)
	var reqs []executor.ExecRequest
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		reqs = append(reqs, req) // optimal_jobs = 1: вызовы последовательны
		return executor.ExecResult{}, os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
	}}
	_, err := NewRunner(repo, exec).RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:       "engprompt",
		TaskPrompt:   "починить Add",
		FrozenBase:   baseSHA,
		Manifest:     manifest,
		GateMode:     gate.ModeRedGreen,
		GateCmd:      "go test -count=1 ./...",
		GateTimeout:  time.Minute,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		N:            8,
		OptimalJobs:  1,
	})
	if err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	if len(reqs) != 8 {
		t.Fatalf("ожидали 8 запросов, получили %d", len(reqs))
	}
	for _, lens := range []string{"surgical", "contract", "boundary", "simplicity", "reliability", "security", "architecture", "performance"} {
		found := 0
		for _, req := range reqs { // порядок запуска кандидатов не задан
			if strings.Contains(req.SystemAppend, "Angle "+lens+": ") {
				found++
			}
		}
		if found != 1 {
			t.Errorf("ракурс %q: ожидали одного кандидата, получили %d", "Angle "+lens, found)
		}
	}
	for i, req := range reqs {
		if !strings.Contains(req.Prompt, "починить Add") {
			t.Errorf("запрос %d: текст задачи изменён: %q", i, req.Prompt)
		}
	}
}
