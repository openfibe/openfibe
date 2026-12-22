package run

import (
	"context"
	"maps"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

func TestEffortSharedProfile(t *testing.T) {
	cfg := &config.Config{
		DefaultPaid: "gpt",
		Profiles:    map[string]config.Profile{"gpt": roleGPT()},
		Modes:       config.Modes{Balanced: &config.ModeSettings{Effort: map[string]string{"planner": "low", "judge": "high"}}},
	}
	p, err := plannerProfile(cfg, SliderBalanced)
	if err != nil || p.Effort != "low" {
		t.Fatalf("planner: %v %v", p, err)
	}
	j, err := judgeProfile(cfg, SliderBalanced)
	if err != nil || j.Effort != "high" || cfg.Profiles["gpt"].Effort != "" {
		t.Fatalf("judge: %v %v", j, err)
	}
}

func TestEffortReachesReviewers(t *testing.T) {
	t.Parallel()
	spec := arvSpec(initDemoRepo(t), "effort-review", "glm", "gemini")
	levels := map[string]string{"judge": "medium", "reviewer/glm": "low", "reviewer/gemini": "high"}
	spec.Config.Modes.Balanced.Effort = levels
	for _, name := range spec.Config.Modes.Balanced.Reviewers {
		p := spec.Config.Profiles[name]
		p.Format = config.FormatOpenAI
		spec.Config.Profiles[name] = p
	}
	ex := &arvExec{review: arvSays, rest: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if want := levels[roleLabel(req)]; req.Profile.Effort != want {
			t.Errorf("%s: got %q, want %q", roleLabel(req), req.Profile.Effort, want)
		}
		return arvSwarm(ctx, req)
	}}
	report, err := NewEngine(ex, uxProber()).RunTask(t.Context(), spec)
	if err != nil || len(ex.asked) != 2 {
		t.Fatalf("run: %v, reviews: %v", err, ex.names())
	}
	for _, req := range ex.asked {
		if req.Profile.Effort != levels["reviewer/"+req.Profile.Name] {
			t.Errorf("reviewer: %+v", req.Profile)
		}
	}
	if !maps.Equal(report.Mode.Effort, levels) {
		t.Fatal(report.Mode)
	}
}
