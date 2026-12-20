package chat_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestSwarmProgressPaid(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("noticed"), chtText("done")))
	e, g := swmNew(t, st, true)
	load := e.load
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := load(repo)
		if err == nil {
			cfg.AgentTimeoutMin = 7
		}
		return cfg, err
	}
	e.restart()
	swmGit(e)
	id := e.create()
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageSwarm})
		for i := 1; i <= 3; i++ {
			s.OnEvent(run.Event{Kind: run.EventCandidateStart, Index: i})
			v := swarm.CandidateResult{Index: i, TimedOut: i == 1}
			if i == 3 {
				v.DQ = "DQ_TEST_TAMPERED"
			}
			s.OnEvent(run.Event{Kind: run.EventCandidateDone, Index: i, Candidate: &v})
		}
		for range 2 {
			s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageRepair})
		}
		return &run.RunReport{Status: run.StatusNeedsHuman, RepairTimedOut: true, RepairError: "repair timed out after 30m0s"}, nil
	})
	x := swmAutoRun(e, id, 1)
	swmWaitRun(e, id, x.ID, history.RunFailed)
	e.wait(id, 1, "итог", func(ev chat.Event) bool {
		return ev.Kind == chat.EventMessage && strings.Contains(string(ev.Message.Content), "repair timed out after")
	})
	if g.calls()[0].AgentTimeout != 7*time.Minute {
		t.Fatal(g.calls()[0].AgentTimeout)
	}
	transcript := e.transcript(id)
	for _, s := range []string{"all 3 candidates failed", "timed out;", "gate failed", "DQ_TEST_TAMPERED", "moved to the repair step", "repair timed out after"} {
		if strings.Count(transcript, s) != 1 {
			t.Fatal(s, transcript)
		}
	}
}

func TestSessionToolScope(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var other string
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("a", "list_sessions", "{}"), chtCall("b", "read_session", fmt.Sprintf(`{"session_id":%q}`, other)), chtCall("c", "swarm_status", fmt.Sprintf(`{"run_id":%d}`, n)), chtCall("d", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)), chtCall("e", "swarm_status", "{}"))
		}
		return chtText("ok")
	})
	e, _ := swmNew(t, st, false)
	swmGit(e)
	id := e.create()
	x, err := e.store.CreateSession(ctx, history.Session{Repo: t.TempDir(), Title: "private-title"})
	e.must(err)
	other = x.ID
	v, err := e.store.AddRun(ctx, history.Run{SessionID: x.ID, Task: "private-run", Slider: "cheap"})
	e.must(err)
	n = v.ID
	swmPropose(e, id, "visible-run")
	e.send(id, "read")
	e.ended(id, 1)
	body := e.transcript(id)
	if strings.Contains(body, "private-") || strings.Count(body, "not found") < 3 || !strings.Contains(body, "visible-run") {
		t.Fatal(body)
	}
}

func TestStopSwarmQuestion(t *testing.T) {
	t.Parallel()
	for _, choice := range []int{1, 0} {
		var n int64
		st := chtNewStand(t, func(i int, r chtRequest) chtReply {
			if i == 0 {
				return chtCalls(chtCall("status", "swarm_status", fmt.Sprintf(`{"run_id":%d}`, n)), chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
			}
			return chtText("ok")
		})
		e, _ := swmNew(t, st, true)
		swmGit(e)
		id := e.create()
		x := swmPropose(e, id, "run")
		n = x.ID
		ctx := context.Background()
		e.must(e.svc.ConfirmSwarm(ctx, id, n))
		swmWaitRun(e, id, n, history.RunRunning)
		e.send(id, "stop")
		p := e.card(id, 1)
		if !strings.Contains(e.transcript(id), "running") {
			t.Fatal(e.transcript(id))
		}
		e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Selected: []int{choice}}}))
		e.ended(id, 1)
		if choice == 0 {
			swmWaitRun(e, id, n, history.RunInterrupted)
		} else {
			if swmRuns(e, id)[0].State != history.RunRunning || !strings.Contains(e.transcript(id), "the user declined") {
				t.Fatal(e.transcript(id))
			}
			e.must(e.svc.StopSwarm(ctx, id, n))
		}
	}
}

func TestThinkingSignatureRetry(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtReply{blocks: []string{`{"type":"thinking","thinking":"secret-old","signature":"sig"}`, `{"type":"text","text":"first"}`}}, chtReply{status: 400, reason: "Invalid `signature` in `thinking` block"}, chtText("retry"), chtText("later")))
	e := chtNew(t, st, nil)
	id := e.create()
	for i := 1; i <= 3; i++ {
		e.send(id, "hi")
		if v := e.ended(id, i); v.State != history.TurnDone {
			t.Fatal(v)
		}
	}
	a := st.all()
	if len(a) != 4 || !strings.Contains(chtBody(a[1]), "secret-old") || strings.Contains(chtBody(a[2])+chtBody(a[3]), "secret-old") {
		t.Fatal(a)
	}
}

func TestSignatureRetryBounded(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"Invalid `signature` in `thinking` block", "other error"} {
		refusal := chtReply{status: 400, reason: reason}
		st := chtNewStand(t, chtSteps(refusal, refusal))
		e := chtNew(t, st, nil)
		id := e.create()
		e.send(id, "hi")
		v := e.ended(id, 1)
		want := 2
		if reason == "other error" {
			want = 1
		}
		if v.State != history.TurnFailed || !strings.Contains(v.Reason, reason) || len(st.all()) != want {
			t.Fatal(v, len(st.all()))
		}
	}
}
