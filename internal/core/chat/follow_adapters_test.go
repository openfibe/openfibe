package chat_test

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/run"
)

func TestFollowRecoveryAdapters(t *testing.T) {
	for _, profile := range []string{"opus", "gpt"} {
		t.Run(profile, func(t *testing.T) {
			home := t.TempDir()
			g := &swmEngine{}
			g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
				return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, GateCmd: "test -f fix", GateTimeoutSec: 10}, nil
			})
			options := func(o *chat.Options) { o.WorktreeRoot = home; o.Swarm = g; reviewOptions(o, &specStub{}) }
			args := []struct{ name, input string }{
				{"write_file", `{"path":"fix","content":"solution"}`},
				{"edit_file", `{"path":"openspec/changes/demo/tasks.md","old_string":"[ ] 2.1","new_string":"[x] 2.1"}`},
				{"commit_step", `{"message":"fix","paths":["fix","openspec/changes/demo/tasks.md"]}`},
			}
			var c *clEnv
			if profile == "opus" {
				steps := []fakeStep{}
				for _, a := range args {
					steps = append(steps, step("", call(a.name, a.name, a.input)))
				}
				c = clNew(t, fakeScript{Runs: [][]fakeStep{{step("", call("start", "start_swarm", swmCall)), step("waiting")}, append(steps, step("checked"))}}, options)
			} else {
				turn := []codextest.Reply{}
				for _, a := range args {
					turn = append(turn, codextest.Reply{Calls: []codextest.AppCall{cxCall(a.name, a.name, a.input)}, Direct: true})
				}
				c = cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("s", "start_swarm", swmCall)}, Direct: true}, codextest.Reply{Text: "waiting"}), cxTurn(append(turn, codextest.Reply{Text: "checked"})...)}}, fakeScript{}, options).clEnv
			}
			wtWrite(t, c.path("openspec/changes/demo/proposal.md"), "Update a.go")
			wtWrite(t, c.path(carryFile), "- [ ] 2.1\n")
			swmGit(c.chtEnv)
			v := viewTree(c.chtEnv, c.id, "status", "")
			viewTree(c.chtEnv, c.id, "create", v.Token)
			c.must(c.enableReviewed(t.Context(), c.id, "demo", 40, profile, 0))
			f := carryWait(c.chtEnv, c.id)
			if f.State != "paused" || f.Code != "finalization_blocked" || f.Spent != 2 || len(f.Results) != 1 || !strings.Contains(c.transcript(c.id), "NEEDS_HUMAN") {
				t.Fatal(f, c.transcript(c.id))
			}
		})
	}
}
