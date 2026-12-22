package chat_test

import (
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
)

func TestEffortChat(t *testing.T) {
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("first"), cxText("second"), cxText("third")}}, fakeScript{}, nil)
	ctx := t.Context()
	load := c.load
	c.load = func(repo string) (*config.Config, error) {
		cfg, err := load(repo)
		cfg.Modes.Balanced = &config.ModeSettings{Orchestrator: "gpt", Effort: map[string]string{"orchestrator": "high"}}
		cfg.Modes.Quality = &config.ModeSettings{Orchestrator: "gpt", Effort: map[string]string{"orchestrator": "max"}}
		cfg.Modes.Cheap = &config.ModeSettings{Orchestrator: "local"}
		return cfg, err
	}
	c.restart()
	send := func(n int, want string) {
		t.Helper()
		if got := rvtTurn(c.chtEnv, c.id, n, "hi", 0); got.State != history.TurnDone {
			t.Fatal(got)
		}
		var req struct{ Effort string }
		c.must(json.Unmarshal(c.sent("turn/start")[n-1].Params, &req))
		if req.Effort != want {
			t.Fatalf("turn %d: %+v, want %q", n, req, want)
		}
	}
	send(1, "high")
	if c.svc.SetEffort(ctx, c.id, "gpt", "wrong") == nil {
		t.Fatal("принят неверный уровень")
	}
	c.must(c.svc.SetEffort(ctx, c.id, "gpt", "low"))
	c.must(c.svc.SetSlider(ctx, c.id, "quality"))
	c.restart()
	if x := c.open(c.id).Session; x.Effort != "low" {
		t.Fatal(x)
	}
	send(2, "low")
	c.must(c.svc.SetEffort(ctx, c.id, "gpt", ""))
	send(3, "max")
	c.must(c.svc.SetEffort(ctx, c.id, "gpt", "low"))
	c.must(c.svc.SetModel(ctx, c.id, "opus"))
	if x := c.open(c.id).Session; x.Effort != "" {
		t.Fatal(x)
	}
	if c.svc.SetEffort(ctx, c.id, "gpt", "high") == nil {
		t.Fatal("принят выбор прежней модели")
	}
	c.must(c.svc.SetEffort(ctx, c.id, "opus", "high"))
	c.must(c.svc.SetSlider(ctx, c.id, "cheap"))
	if x := c.open(c.id).Session; x.Effort != "" {
		t.Fatal(x)
	}
}

func TestEffortClaudeReset(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("first")}, {step("second")}}}, nil)
	for i, level := range []string{"high", ""} {
		c.must(c.svc.SetEffort(t.Context(), c.id, "opus", level))
		c.send(c.id, "question")
		if got := c.ended(c.id, i+1); got.State != history.TurnDone {
			t.Fatal(got)
		}
		if got, ok := argOf(c.runs()[i].Args, "--effort"); got != level || ok != (level != "") {
			t.Fatalf("effort: %q, %v", got, ok)
		}
	}
}
