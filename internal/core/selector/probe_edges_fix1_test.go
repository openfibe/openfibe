package selector

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// fix-gate-git-edges (ревью d034574): путь пакета с пробелом в итоговой строке go test.

func TestIsBuildFailureSpaceInPackagePath(t *testing.T) {
	cases := []struct {
		out  string
		want bool
	}{
		{"FAIL\texample.com/demo/odd dir [setup failed]\n", true},
		{"FAIL\texample.com/demo/odd dir [build failed]\r\n", true},
		{"--- FAIL: TestOdd (0.00s)\nFAIL\nFAIL\texample.com/demo/odd dir\t0.01s\n", false},
	}
	for _, c := range cases {
		if got := isBuildFailure(c.out); got != c.want {
			t.Errorf("isBuildFailure(%q) = %v, want %v", c.out, got, c.want)
		}
	}
}

func TestRunBlindProbesSpaceDirIsSkipped(t *testing.T) {
	repo, base := initFilterRepo(t)
	rel := "odd dir/fibe_probe_01_test.go"
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeIn(t, req.WorkDir, rel, "package odd_test\n\nimport \"testing\"\n\nfunc TestOdd(t *testing.T) {}\n")
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	pm, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "space",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 60 * time.Second,
	})
	if err != nil {
		t.Fatalf("RunBlindProbes: %v", err)
	}
	if pm == nil || strings.Join(pm.SkippedFiles, ",") != rel {
		t.Fatalf("зонд в каталоге с пробелом не собирается (go: недопустимый путь импорта) — должен быть в skipped_files: %+v", pm)
	}
}
