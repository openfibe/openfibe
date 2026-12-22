package codex_test

import (
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/executor"
)

func TestEffortCodex(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(message, okTurn), App: codextest.App{Models: `{"data":[{"model":"gpt","supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"max"}]}]}`}})
	models, err := codex.Models(t.Context(), bin)
	if err != nil || len(models) != 1 || !slices.Equal(models[0].Efforts, []string{"high", "max"}) {
		t.Fatalf("%v %v", models, err)
	}
	req := request(workDir(t, nil), bin, executor.ModeReadOnly)
	req.Profile.Effort = "high"
	if r := mustRun(t, req); r.IsError || !slices.Contains(launched(t).Args, `model_reasoning_effort="high"`) {
		t.Fatalf("%+v", r)
	}
}
