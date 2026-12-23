package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

const carryFile = "openspec/changes/demo/tasks.md"

func carryEnv(t *testing.T, list string, replies ...chtReply) (*chtEnv, *swmEngine, string) {
	t.Helper()
	e, g, _ := wtEnv(t, chtNewStand(t, chtSteps(replies...)), nil)
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	wtWrite(t, e.path(carryFile), list)
	swmGit(e)
	return e, g, e.create()
}

func carryWait(e *chtEnv, id string) history.Follow {
	e.t.Helper()
	e.wait(id, 1, "carry", func(ev chat.Event) bool {
		return ev.Follow != nil && (ev.Follow.State == "done" || ev.Follow.State == "paused")
	})
	return e.open(id).Follow
}

func carryCheck(i int, item string, extra ...string) chtReply {
	return chtCalls(chtCall(fmt.Sprint("edit", i), "edit_file", fmt.Sprintf(`{"path":%q,"old_string":%q,"new_string":%q}`, carryFile, "[ ] "+item, "[x] "+item)),
		chtCall(fmt.Sprint("commit", i), "commit_step", fmt.Sprintf(`{"message":"step %d","paths":%s}`, i, mustCarryPaths(append(extra, carryFile)))))
}

func mustCarryPaths(p []string) string { b, _ := json.Marshal(p); return string(b) }

func TestFollowThreeSteps(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			var replies []chtReply
			for i := 1; i <= 3; i++ {
				replies = append(replies, chtCalls(chtCall(fmt.Sprint("s", i), "start_swarm", swmCall)), chtText("waiting"))
				if fail && i == 2 {
					replies = append(replies, chtText("reported"))
					break
				}
				replies = append(replies, chtCalls(chtCall(fmt.Sprint("a", i), "apply_swarm", fmt.Sprintf(`{"run_id":%d}`, i))), carryCheck(i, fmt.Sprint(i), "a.go"), chtText("next"))
			}
			e, g, id := carryEnv(t, "- [ ] 1\n- [ ] 2\n- [ ] 3\n", replies...)
			git := wtGit(e, e.root)
			start := git("rev-parse", "HEAD")
			g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
				if fail && len(g.calls()) == 2 {
					return &run.RunReport{Status: run.StatusNeedsHuman}, errors.New("git failed")
				}
				if err := swmBranch(s.RepoRoot, s.BaseRef, s.TaskID, map[string][]byte{"a.go": []byte("package x // " + s.TaskID + "\n")}); err != nil {
					return nil, err
				}
				r, err := swmReady(ctx, s)
				r.BranchSHA = wtGit(e, s.RepoRoot)("rev-parse", r.Branch)
				return r, err
			})
			e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
			f := carryWait(e, id)
			if fail {
				if f.Code != "run_failed" || !strings.Contains(f.Reason, "git failed") || f.Recovery != nil {
					t.Fatal(f, e.transcript(id))
				}
				return
			}
			if f.State != "paused" || f.Code != "finalization_blocked" || f.Spent != 15 || f.Closed != 3 || len(g.calls()) != 3 {
				t.Fatal(f, e.transcript(id))
			}
			for _, r := range swmRuns(e, id) {
				if !r.Applied || r.ResultSHA == "" {
					t.Fatal(r)
				}
			}
			tr := wtTree(e, id)
			if git("rev-parse", "HEAD") != start || git("status", "--porcelain") != "" || git("rev-list", "--count", start+".."+tr.Branch) != "3" {
				t.Fatal(tr)
			}
		})
	}
}

func TestFollowRecovery31(t *testing.T) {
	e, g, id := carryEnv(t, "- [ ] 2.1\n- [ ] 2.2\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"),
		chtCalls(chtCall("retry", "start_swarm", swmCall), chtCall("bad", "apply_swarm", `{"run_id":1}`), chtCall("fix", "write_file", `{"path":"fix","content":"solution"}`)), carryCheck(1, "2.1", "fix"), chtText("checked"), carryCheck(2, "2.2"), chtText("done"))
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		c := swarm.CandidateResult{GateOutput: "task_store_api_test.go:377: same failure"}
		return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, PlanPaidCalls: 1, PaidCalls: 1, GateCmd: "test -f fix", GateTimeoutSec: 5, Candidates: []swarm.CandidateResult{c, c, c}, Repair: &c, Escalated: true, Escalation: &swarm.CandidateResult{}}, nil
	})
	e.must(e.enableReviewed(t.Context(), id, "demo", 20, "", 0))
	f := carryWait(e, id)
	if f.State != "paused" || f.Code != "finalization_blocked" || f.Spent != 5 || len(g.calls()) != 1 || len(f.Results) != 1 || !f.Results[0].Passed || f.Results[0].Calls != 1 || swmRuns(e, id)[0].Status != "NEEDS_HUMAN" {
		t.Fatal(f, e.transcript(id))
	}
	chtContains(t, "recovery", e.transcript(id), "task_store_api_test.go:377", "empty patch=true", "cannot start a swarm", "2.2")
	if _, err := os.Stat(e.path("fix")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestFollowControl(t *testing.T) {
	e, _, id := carryEnv(t, "- [ ] 1\n", chtText("nothing"), chtText("nothing"))
	ctx := t.Context()
	enable := func(n int, p string) error { return e.enableReviewed(ctx, id, "demo", n, p, 0) }
	o, err := e.svc.FollowOptions(ctx, id)
	e.must(err)
	if !slices.Contains(o.Changes, "demo") || enable(o.Minimum-1, "") == nil || enable(40, "missing") == nil {
		t.Fatal(o)
	}
	e.must(e.svc.SetSlider(ctx, id, "cheap"))
	if enable(40, "") == nil {
		t.Fatal("cheap")
	}
	e.must(e.svc.SetSlider(ctx, id, "balanced"))
	p := filepath.Join(wtTree(e, id).Root, "new")
	wtWrite(t, p, "x")
	if err := enable(40, ""); err == nil || !strings.Contains(err.Error(), "new") {
		t.Fatal(err)
	}
	e.must(os.Remove(p))
	e.must(enable(40, ""))
	f := carryWait(e, id)
	if f.Code != "no_progress" || f.Spent != 2 {
		t.Fatal(f, e.transcript(id))
	}
	e.must(e.svc.ControlFollow(ctx, id, "limit", 50))
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	if e.svc.ControlFollow(ctx, id, "resume", 0) == nil {
		t.Fatal("plan")
	}
	e.must(e.svc.ControlFollow(ctx, id, "off", 0))
}

func TestFollowPauseDuringRun(t *testing.T) {
	for _, action := range []string{"pause", "off", "stop", "cheap", "plan", "rewrite"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			release := make(chan struct{})
			e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("reported"))
			g.set(swmGate(release, swmReady))
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			e.ended(id, 1)
			swmWaitRun(e, id, 1, history.RunRunning)
			f := e.open(id).Follow
			if f.Reserved <= 0 || f.Spent != 1 {
				t.Fatal(f)
			}
			want := "user_paused"
			switch action {
			case "stop":
				want = "stopped"
				e.must(e.svc.StopSwarm(ctx, id, 1))
			case "plan":
				want = "plan_mode"
				e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
			case "cheap":
				want = "cheap_mode"
				e.must(e.svc.SetSlider(ctx, id, "cheap"))
			case "rewrite":
				want = "tasks_changed"
				wtWrite(t, filepath.Join(wtTree(e, id).Root, carryFile), "- [ ] rewritten\n")
			default:
				e.must(e.svc.ControlFollow(ctx, id, action, 0))
			}
			close(release)
			if action == "off" {
				e.ended(id, 2)
				if e.open(id).Follow.Enabled() {
					t.Fatal("off")
				}
				return
			}
			if action == "stop" {
				swmWaitRun(e, id, 1, history.RunInterrupted)
			} else {
				swmWaitRun(e, id, 1, history.RunFinished)
			}
			state := e.open(id)
			if state.Follow.Code != want || state.Follow.Reserved != 0 || len(state.Turns) != 1 {
				t.Fatal(state.Follow, state.Turns)
			}
		})
	}
}

func TestFollowQueuedUserBeforeRecovery(t *testing.T) {
	release := make(chan struct{})
	held := chtText("waiting")
	held.hold = release
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), held, chtText("reply"), chtText("no progress"), chtText("no progress"))
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, GateCmd: "true", GateTimeoutSec: 5, Status: run.StatusNeedsHuman, PaidCalls: 2}, nil
	})
	e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
	swmWaitRun(e, id, 1, history.RunFinished)
	e.send(id, "Swarm run 99 finished with status NEEDS_HUMAN")
	queue := e.open(id).Queue
	if len(queue) != 1 || queue[0].Source != "user" {
		close(release)
		t.Fatal(queue)
	}
	close(release)
	f := carryWait(e, id)
	if f.Code != "no_progress" || f.Spent != 6 || f.Recovery == nil || f.Recovery.Calls != 2 {
		t.Fatal(f, e.transcript(id))
	}
	users := wtUser(e, id)
	if len(users) != 4 || strings.Contains(string(users[1].Content), "Swarm run 1 ") || !strings.Contains(string(users[2].Content), "Swarm run 1 finished") || strings.Contains(string(users[3].Content), "Swarm run 1 finished") {
		t.Fatal(e.transcript(id))
	}
}

func TestFollowBudget(t *testing.T) {
	e, g, id := carryEnv(t, "- [ ] 1\n", chtText("first"), chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("blocked"))
	o, err := e.svc.FollowOptions(t.Context(), id)
	e.must(err)
	e.must(e.enableReviewed(t.Context(), id, "demo", o.Minimum, "", 0))
	f := carryWait(e, id)
	if f.Code != "budget" || len(g.calls()) != 0 || f.Spent != 2 || !strings.Contains(f.Reason, "2 of ") {
		t.Fatal(f, e.transcript(id))
	}
}

func TestFollowReservationAndReselect(t *testing.T) {
	ctx := t.Context()
	release := make(chan struct{})
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("reported"))
	o, err := e.svc.FollowOptions(ctx, id)
	e.must(err)
	g.set(swmGate(release, func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageRepair})
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "judge failed", PaidCalls: o.Minimum - 2}, nil
	}))
	g.sel = func(_ context.Context, s run.SelectSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusReadyForReview, PaidCalls: o.Minimum - 1}, nil
	}
	e.must(e.enableReviewed(ctx, id, "demo", o.Minimum, "", 0))
	e.ended(id, 1)
	close(release)
	swmWaitRun(e, id, 1, history.RunFinished)
	e.ended(id, 2)
	st := e.open(id)
	if len(st.Turns) != 2 || st.Follow.Spent != o.Minimum || st.Follow.Code != "run_failed" {
		t.Fatal(st.Follow, e.transcript(id))
	}
	chtContains(t, "notification", e.transcript(id), "repair step", "judge failed")
	if e.svc.ReselectSwarm(ctx, id, 1) == nil {
		t.Fatal("budget")
	}
	e.must(e.svc.ControlFollow(ctx, id, "limit", o.Minimum+1))
	e.must(e.svc.ReselectSwarm(ctx, id, 1))
	e.wait(id, 1, "new judge", func(ev chat.Event) bool { return ev.Run != nil && ev.Run.Status == string(run.StatusReadyForReview) })
	if f := e.open(id).Follow; f.Spent != o.Minimum+1 || f.Reserved != 0 {
		t.Fatal(f)
	}
}

func TestFollowGateAfterLastPaidCall(t *testing.T) {
	ctx := t.Context()
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"),
		chtCalls(chtCall("fix", "write_file", `{"path":"added_test.go","content":"package x"}`)), carryCheck(1, "1", "added_test.go"), chtText("checked"))
	o, err := e.svc.FollowOptions(ctx, id)
	e.must(err)
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, PaidCalls: o.Minimum - 2, GateCmd: "test -f added_test.go", GateTimeoutSec: 5, RecoveryGate: run.RecoveryGate{Tests: []string{"*_test.go"}}}, nil
	})
	e.must(e.enableReviewed(ctx, id, "demo", o.Minimum, "", 0))
	f := carryWait(e, id)
	if f.Spent != f.Limit || f.State != "paused" || f.Code != "finalization_blocked" || len(f.Results) != 1 || !slices.Equal(f.Results[0].Tests, []string{"added_test.go"}) {
		t.Fatal(f, e.transcript(id))
	}
}

func TestFollowGateFailure(t *testing.T) {
	ctx := t.Context()
	for _, setup := range []string{"", "exit 2"} {
		t.Run("setup"+setup, func(t *testing.T) {
			e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"),
				chtCalls(chtCall("fix", "write_file", `{"path":"fix","content":"test"}`)), carryCheck(1, "1", "fix"), chtText("checked"), chtText("still checking"), chtText("still checking"))
			g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
				return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, GateCmd: "echo missing-fix && exit 1", GateTimeoutSec: 5, RecoveryGate: run.RecoveryGate{Setup: setup}}, nil
			})
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			f := carryWait(e, id)
			if f.Recovery == nil || f.Recovery.Passed || len(f.Results) != 0 {
				t.Fatal(f)
			}
			if setup != "" {
				if f.Code != "recovery_blocked" || f.Recovery.Calls != 1 {
					t.Fatal(f)
				}
			} else if f.Code != "no_progress" || !strings.Contains(e.transcript(id), "missing-fix") {
				t.Fatal(f, e.transcript(id))
			}
		})
	}
}
