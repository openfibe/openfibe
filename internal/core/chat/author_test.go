package chat_test

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestAuthorReserveInQueue(t *testing.T) {
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	first := swmPropose(e, id, "one")
	e.must(e.svc.ConfirmSwarm(ctx, id, first.ID))
	swmWaitRun(e, id, first.ID, history.RunRunning)
	second := swmPropose(e, id, "two")
	e.must(e.svc.ConfirmSwarm(ctx, id, second.ID))
	e.must(e.svc.SetModel(ctx, id, "other"))
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{Status: run.StatusNeedsHuman, Error: "test_author: broken x_test.go:5"}, nil
	})
	close(release)
	r := swmWaitRun(e, id, second.ID, history.RunFinished)
	calls := g.calls()
	if r.ReserveModel != "local" || len(calls) != 2 || calls[1].ReserveModel == nil || *calls[1].ReserveModel != "local" || !strings.Contains(r.Error, "x_test.go:5") {
		t.Fatal(r)
	}
}

func TestBrokenSwarmNote(t *testing.T) {
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("noticed"), chtText("done")))
	e, g := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageSwarm})
		s.OnEvent(run.Event{Kind: run.EventCandidateStart, Index: 1})
		s.OnEvent(run.Event{Kind: run.EventCandidateDone, Index: 1, Candidate: &swarm.CandidateResult{Index: 1}})
		s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageTestAuthor})
		return &run.RunReport{Status: run.StatusNeedsHuman, Error: "test_author: broken x_test.go:5"}, nil
	})
	x := swmAutoRun(e, id, 1)
	swmWaitRun(e, id, x.ID, history.RunFinished)
	e.wait(id, 1, "result", func(ev chat.Event) bool {
		return ev.Kind == chat.EventMessage && strings.Contains(string(ev.Message.Content), "x_test.go:5")
	})
	for _, s := range []string{"gate failed", "fixing its broken test", "recheck the existing patches", "x_test.go:5"} {
		if strings.Count(e.transcript(id), s) != 1 {
			t.Fatal(e.transcript(id))
		}
	}
}
