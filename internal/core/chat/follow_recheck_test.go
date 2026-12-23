package chat_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func carryNeedsHuman(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
	return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, GateCmd: "test -f a.go", GateTimeoutSec: 10, PaidCalls: 1}, nil
}

func TestCarryGuard(t *testing.T) {
	for _, scenario := range []string{"question", "failed_tool", "control"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			ready := make(chan struct{})
			release := make(chan struct{})
			var pre chtReply
			if scenario == "question" {
				pre = chtCalls(chtCall("q", "ask_user", `{"questions":[{"question":"Continue?","kind":"text"}]}`))
			} else {
				pre = chtCalls(chtCall("a", "apply_swarm", `{"run_id":1}`))
			}
			write := chtCalls(chtCall("edit", "edit_file", `{"path":"a.go","old_string":"package x","new_string":"package y"}`))
			steps := []chtReply{chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting")}
			if scenario != "control" {
				steps = append(steps, pre)
			}
			nwrite := len(steps)
			steps = append(steps, write, carryCheck(1, "1", "a.go"), chtText("done"), chtText("wait"))
			st := chtNewStand(t, func(n int, r chtRequest) chtReply {
				if n == nwrite && scenario != "question" {
					close(ready)
					select {
					case <-release:
					case <-time.After(chtWait):
						return chtReply{status: 500}
					}
				}
				return chtSteps(steps...)(n, r)
			})
			e, g, _ := wtEnv(t, st, nil)
			g.set(carryNeedsHuman)
			wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
			wtWrite(t, e.path(carryFile), "- [ ] 1\n")
			swmGit(e)
			id := e.create()
			root := wtTree(e, id).Root
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			if scenario == "question" {
				p := e.card(id, 1)
				wtWrite(t, filepath.Join(root, "a.go"), "package x // user draft\n")
				err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "continue"}})
				if err == nil || e.open(id).Follow.Code != "recovery_blocked" || len(st.all()) != 3 {
					t.Fatal("expected blocked answer", err)
				}
				e.must(e.svc.Stop(ctx, id))
			} else {
				select {
				case <-ready:
				case <-time.After(chtWait):
					t.Fatal("missing first edit")
				}
				wtWrite(t, filepath.Join(root, "a.go"), "package x // user draft\n")
				close(release)
			}
			f := carryWait(e, id)
			e.ended(id, 2)
			committed := wtGit(e, root)("show", "HEAD:a.go")
			t.Logf("state=%s code=%s committed=%q", f.State, f.Code, committed)
			if f.Code != "recovery_blocked" || strings.Contains(committed, "user draft") {
				t.Error("user changes committed by recovery")
			}
		})
	}
}

func TestCarryFailureWithQueue(t *testing.T) {
	ctx := t.Context()
	release := make(chan struct{})
	held := chtText("waiting")
	held.hold = release
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), held, chtText("reported"), chtText("reported again"))
	g.set(func(c context.Context, s run.DoSpec) (*run.RunReport, error) {
		return nil, errors.New("unique failure 971")
	})
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	swmWaitRun(e, id, 1, history.RunFailed)
	e.send(id, "queued user text")
	close(release)
	e.ended(id, 2)
	// Закрытие хода и выбор продолжения сериализованы на d.mu.
	state := e.open(id)
	for _, m := range wtUser(e, id) {
		t.Logf("turn %d: %s", m.Turn, m.Content)
	}
	t.Logf("turns=%d spent=%d", len(state.Turns), state.Follow.Spent)
	if state.Follow.Notice != "" || len(state.Turns) != 2 || state.Follow.Spent != 2 || strings.Count(e.transcript(id), "unique failure 971") != 1 {
		t.Error("duplicate paid report")
	}
}

func TestCarryStaged(t *testing.T) {
	ctx := t.Context()
	ready := make(chan struct{})
	release := make(chan struct{})
	write := chtCalls(chtCall("edit", "edit_file", `{"path":"a.go","old_string":"package x","new_string":"package y"}`))
	steps := []chtReply{chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), write, carryCheck(1, "1", "a.go"), chtText("done"), chtText("wait")}
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if n == 2 {
			close(ready)
			select {
			case <-release:
			case <-time.After(chtWait):
				return chtReply{status: 500}
			}
		}
		return chtSteps(steps...)(n, r)
	})
	e, g, _ := wtEnv(t, st, nil)
	g.set(carryNeedsHuman)
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	wtWrite(t, e.path(carryFile), "- [ ] 1\n")
	swmGit(e)
	id := e.create()
	root := wtTree(e, id).Root
	git := wtGit(e, root)
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	select {
	case <-ready:
	case <-time.After(chtWait):
		t.Fatal("missing edit")
	}
	wtWrite(t, filepath.Join(root, "a.go"), "package x // staged draft\n")
	git("add", "a.go")
	git("restore", "--source=HEAD", "--worktree", "a.go")
	t.Log("before", git("status", "--short"), git("show", ":a.go"))
	close(release)
	f := carryWait(e, id)
	e.ended(id, 2)
	staged := git("show", ":a.go")
	t.Logf("state=%s code=%s staged=%q", f.State, f.Code, staged)
	if f.Code != "recovery_blocked" || !strings.Contains(staged, "staged draft") {
		t.Error("staged changes overwritten")
	}
}

func TestCarryResumeAccounting(t *testing.T) {
	ctx := t.Context()
	hold := chtText("held")
	hold.hold = make(chan struct{})
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("waiting"), chtText("report"),
		chtCalls(chtCall("s2", "start_swarm", swmCall)), chtText("waiting again"), hold, chtText("no progress"), chtText("no progress"))
	g.set(func(c context.Context, s run.DoSpec) (*run.RunReport, error) {
		if len(g.calls()) == 1 {
			return &run.RunReport{TaskID: s.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "judge busy", PaidCalls: 2}, nil
		}
		return carryNeedsHuman(c, s)
	})
	started := make(chan struct{})
	g.sel = func(c context.Context, s run.SelectSpec) (*run.RunReport, error) {
		s.OnEvent(swmUsage(run.Usage{Paid: run.Spend{Calls: 3}}))
		close(started)
		<-c.Done()
		return nil, c.Err()
	}
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.ended(id, 2)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	e.wait(id, 1, "held", func(ev chat.Event) bool { return ev.Delta != nil && ev.Delta.Text == "he" })
	e.must(e.svc.ReselectSwarm(ctx, id, 1))
	select {
	case <-started:
	case <-time.After(chtWait):
		t.Fatal("missing retry")
	}
	snapshot := filepath.Join(t.TempDir(), "crash.db")
	db, err := sql.Open("sqlite", e.db)
	e.must(err)
	_, err = db.Exec("VACUUM INTO ?", snapshot)
	e.must(err)
	e.must(db.Close())
	e.shutdown()
	e.db = snapshot
	e.restart()
	st := e.open(id)
	f := st.Follow
	t.Logf("restart spent=%d reserved=%d run1=%s oldPaid=%d usage=%v delivered=%t", f.Spent, f.Reserved, st.Swarm.Runs[0].State, f.Charges[1], st.Swarm.Runs[0].Usage, f.Recovery.Delivered)
	if st.Swarm.Runs[0].State != history.RunInterrupted || f.Code != "restarted" {
		t.Fatal("bad setup")
	}
	beforeSpent, beforeTurns := f.Spent, len(st.Turns)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	e.ended(id, 5)
	st = e.open(id)
	f = st.Follow
	t.Logf("after resume spent=%d reserved=%d charges=%v", f.Spent, f.Reserved, f.Charges)
	if f.Reserved != 0 || f.Charges[1] != 3 || f.Recovery == nil || f.Recovery.RunID != 2 || f.Spent != beforeSpent+1+len(st.Turns)-beforeTurns {
		t.Error("interrupted retry still reserved after resume")
	}
}

func TestCarryAnswerStop(t *testing.T) {
	ctx := t.Context()
	blocked, release := make(chan struct{}), make(chan struct{})
	var hold atomic.Bool
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("ask", "ask_user", `{"questions":[{"question":"continue?","kind":"text"}]}`)), chtText("answer")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) {
		o.SkillRoots = func(string) []skills.Root {
			if hold.Swap(false) {
				close(blocked)
				<-release
			}
			return nil
		}
	})
	swmGit(e)
	id := e.create()
	e.send(id, "start")
	q := e.card(id, 1)
	hold.Store(true)
	answer := make(chan error, 1)
	stop := make(chan error, 1)
	go func() { answer <- e.svc.Answer(ctx, id, q.ID, []chat.Answer{{Text: "yes"}}) }()
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("no profile load")
	}
	go func() { stop <- e.svc.Stop(ctx, id) }()
	select {
	case err := <-stop:
		close(release)
		e.must(err)
	case <-time.After(3 * time.Second):
		t.Error("Stop still blocked after 3s while Answer prepares profile")
		close(release)
		t.Log("stop after releasing profile", <-stop)
	}
	if err := <-answer; !errors.Is(err, history.ErrNotFound) {
		t.Fatalf("late answer: %v", err)
	}
	if state := e.open(id); len(st.all()) != 1 || len(state.Turns) != 1 || state.Turns[0].State != history.TurnStopped || len(state.Pending) > 0 {
		t.Fatal(state.Turns, state.Pending)
	}
}

type repeatJudgeExec struct {
	incomplete bool
	calls      atomic.Int32
}

func (ex *repeatJudgeExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	ex.calls.Add(1)
	if req.Profile.Name == "reviewer" {
		return executor.ExecResult{StructuredOutput: json.RawMessage(`{"summary":"ok","findings":[]}`)}, nil
	}
	verdict, winner, status, defects := "winner", "A", "complete", []string{}
	if ex.incomplete {
		verdict, winner, status, defects = "all_incomplete", "", "incomplete", []string{"incomplete"}
	}
	var cands []map[string]any
	for _, id := range []string{"A", "B"} {
		cands = append(cands, map[string]any{"id": id, "status": status, "defects": defects})
	}
	b, err := json.Marshal(map[string]any{"verdict": verdict, "winner": winner, "candidates": cands, "summary": "test"})
	return executor.ExecResult{StructuredOutput: b}, err
}
func TestCarryJudgeRetry(t *testing.T) {
	for _, which := range []string{"budget", "gate"} {
		t.Run(which, func(t *testing.T) {
			ctx := t.Context()
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("failure reported"),
				chtCalls(chtCall("fix", "write_file", `{"path":"fix","content":"solution"}`)), carryCheck(1, "1", "fix"), chtText("checked"), chtText("wait"), chtText("wait")))
			e, g, _ := wtEnv(t, st, nil)
			wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
			wtWrite(t, e.path(carryFile), "- [ ] 1\n")
			wtWrite(t, e.path(".gitignore"), "node_modules/\n.fibe/\n")
			swmGit(e)
			id := e.create()
			load := e.load
			var reduced atomic.Bool
			e.load = func(root string) (*config.Config, error) {
				cfg, err := load(root)
				maxCalls := 8
				if reduced.Load() {
					maxCalls = 4
				}
				cfg.Profiles["judge"] = config.Profile{Name: "judge", Family: "anthropic", Kind: config.KindClaudeSub, Lane: config.LanePaid, Model: "test"}
				cfg.Profiles["reviewer"] = config.Profile{Name: "reviewer", Family: "openai", Kind: config.KindCodexSub, Lane: config.LanePaid, Model: "test"}
				cfg.Modes.Balanced = &config.ModeSettings{MaxPaidCalls: &maxCalls, Judge: "judge", Reviewers: []string{"reviewer"}}
				return cfg, err
			}
			e.restart()
			ex := &repeatJudgeExec{incomplete: which == "gate"}
			g.sel = run.NewEngine(ex, nil).SelectTask
			g.set(func(c context.Context, s run.DoSpec) (*run.RunReport, error) {
				dir := filepath.Join(s.RepoRoot, ".fibe", "runs", s.TaskID)
				rep := &run.RunReport{TaskID: s.TaskID, RunDir: dir, Status: run.StatusJudgeUnavailable, BaseSHA: s.BaseRef, FrozenSHA: s.BaseRef, Slider: run.SliderBalanced, PlanPaidCalls: 1, PaidCalls: 2, MaxPaidCalls: 7, GateCmd: "test -f node_modules/required", GateTimeoutSec: 5, RecoveryGate: run.RecoveryGate{Setup: "mkdir -p node_modules && touch node_modules/required", Deps: []string{"node_modules"}, Tests: []string{"*_test.go"}, Isolated: true}}
				wtWrite(t, filepath.Join(dir, "task.md"), "fix")
				for i := 1; i <= 2; i++ {
					rep.Candidates = append(rep.Candidates, swarm.CandidateResult{Index: i, Family: "local", GatePassed: true, Lane: config.LaneFree, SourceFiles: []string{"a.go"}})
					wtWrite(t, filepath.Join(dir, fmt.Sprintf("c%d.patch", i)), fmt.Sprintf("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-package x\n+package x // candidate %d\n", i))
				}
				b, err := json.Marshal(rep)
				if err != nil {
					return nil, err
				}
				wtWrite(t, filepath.Join(dir, "report.json"), string(b))
				return rep, nil
			})
			wtGit(e, e.root)("config", "user.name", "tester")
			wtGit(e, e.root)("config", "user.email", "tester@example.org")
			wtWrite(t, filepath.Join(e.root, ".git", "info", "exclude"), ".fibe/\nnode_modules/\n")
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			e.ended(id, 2)
			f := e.open(id).Follow
			if f.Code != "run_failed" || f.Spent != 5 {
				t.Fatal(f)
			}
			if which == "budget" {
				reduced.Store(true)
				e.must(e.svc.ControlFollow(ctx, id, "limit", 6))
			}
			if err := e.svc.ReselectSwarm(ctx, id, 1); err != nil {
				if which != "budget" || !strings.Contains(err.Error(), "limit") || ex.calls.Load() != 0 {
					t.Fatal(err)
				}
				return
			}
			e.wait(id, 1, "reselect", func(ev chat.Event) bool {
				return ev.Run != nil && ev.Run.State == history.RunFinished && ev.Run.Status != string(run.StatusJudgeUnavailable) || ev.Run != nil && ev.Run.State == history.RunFailed
			})
			state := e.open(id)
			f = state.Follow
			r := state.Swarm.Runs[0]
			t.Logf("retry status=%s err=%s calls=%d spent=%d/%d", r.Status, r.Error, ex.calls.Load(), f.Spent, f.Limit)
			if which == "budget" {
				if f.Spent > f.Limit {
					t.Error("retry exceeded limit")
				}
				return
			}
			t.Logf("recovery data=%s", r.RecoveryGate)
			if f.Recovery == nil {
				t.Fatal("no recovery")
			}
			var saved struct{ Gate run.RecoveryGate }
			e.must(json.Unmarshal([]byte(r.RecoveryGate), &saved))
			original := run.RecoveryGate{Command: "test -f node_modules/required", Timeout: 5 * time.Second, Setup: "mkdir -p node_modules && touch node_modules/required", Deps: []string{"node_modules"}, Tests: []string{"*_test.go"}, Isolated: true}
			control, err := original.Check(ctx, wtTree(e, id).Root, r.Base, nil)
			e.must(err)
			t.Logf("control with original preparation passed=%v", control.Passed)
			if !control.Passed {
				t.Fatal("control failed")
			}
			if saved.Gate.Setup == "" || len(saved.Gate.Deps) == 0 || !saved.Gate.Isolated {
				t.Error("lost gate preparation after judge retry")
			}
			e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
			e.wait(id, 1, "gate", func(ev chat.Event) bool {
				return ev.Follow != nil && ev.Follow.Recovery != nil && ev.Follow.Recovery.GateHash != ""
			})
			after := e.open(id)
			if after.Follow.State != "paused" || after.Follow.Code != "finalization_blocked" || len(after.Follow.Results) != 1 || !after.Follow.Results[0].Passed {
				t.Fatal(after.Follow)
			}
		})
	}
}

func TestCarryRecoveryForeignEdits(t *testing.T) {
	for _, scenario := range []string{"command", "resume", "other_tasks"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			dir := t.TempDir()
			started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
			held := chtText("halted")
			held.hold = make(chan struct{})
			command := fmt.Sprintf("touch %q && while [ ! -e %q ]; do sleep 0.05; done", started, release)
			intermediate := chtCalls(chtTerminal("test", command))
			if scenario == "resume" {
				intermediate = held
			}
			if scenario == "other_tasks" {
				intermediate = chtCalls(chtCall("q", "ask_user", `{"questions":[{"question":"continue?","kind":"text"}]}`))
			}
			e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), intermediate, chtCalls(chtCall("edit", "edit_file", `{"path":"a.go","old_string":"package x","new_string":"package y"}`)), carryCheck(1, "1", "a.go"), chtText("done"))
			g.set(carryNeedsHuman)
			root := wtTree(e, id).Root
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			switch scenario {
			case "command":
				card := e.card(id, 1)
				e.must(e.svc.Decide(ctx, id, card.ID, chat.Decision{Allow: true}))
				deadline := time.Now().Add(chtWait)
				for {
					if _, err := os.Stat(started); err == nil {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("command did not start")
					}
					time.Sleep(10 * time.Millisecond)
				}
				wtWrite(t, filepath.Join(root, "a.go"), "package x // draft\n")
				wtWrite(t, release, "ok")
				if f := carryWait(e, id); f.Code != "recovery_blocked" {
					t.Fatal(f)
				}
			case "resume":
				e.wait(id, 1, "held", func(ev chat.Event) bool { return ev.Delta != nil && ev.Delta.Text == "hal" })
				e.restart()
				wtWrite(t, filepath.Join(root, "a.go"), "package x // draft\n")
				if err := e.svc.ControlFollow(ctx, id, "resume", 0); err == nil {
					t.Fatal("accepted unrelated change")
				}
			case "other_tasks":
				p := e.card(id, 1)
				wtWrite(t, filepath.Join(root, "openspec/changes/another/tasks.md"), "- [ ] draft\n")
				if err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "yes"}}); err == nil || e.open(id).Follow.Code != "recovery_blocked" {
					t.Fatal("accepted changed task list")
				}
			}
			if got := wtGit(e, root)("show", "HEAD:a.go"); got != "package x" {
				t.Fatal(got)
			}
		})
	}
}

// Ручной ход, начатый на паузе, не должен приобретать право коммита
// посреди работы при возобновлении ранее прерванной доработки.
func TestCarryResumeDuringManualTurn(t *testing.T) {
	ctx := t.Context()
	held := chtText("interrupted")
	held.hold = make(chan struct{})
	release := make(chan struct{})
	manual := chtCalls(chtCall("c", "commit_step", `{"message":"manual","paths":["a.go"]}`))
	manual.hold = release
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), held, manual, chtText("done"))
	g.set(carryNeedsHuman)
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.wait(id, 1, "recovery", func(ev chat.Event) bool { return ev.Delta != nil && ev.Delta.Text == "inter" })
	e.must(e.svc.Stop(ctx, id))
	root := wtTree(e, id).Root
	wtWrite(t, filepath.Join(root, "a.go"), "package x // draft\n")
	e.send(id, "manual request")
	e.wait(id, 1, "manual call", func(ev chat.Event) bool { return ev.Delta != nil && ev.Delta.ToolID == "c" })
	err := e.svc.ControlFollow(ctx, id, "resume", 0)
	close(release)
	e.ended(id, 3)
	head := wtGit(e, root)("show", "HEAD:a.go")
	if !errors.Is(err, chat.ErrBusy) || head != "package x" {
		t.Fatalf("resume: %v, HEAD:a.go = %q", err, head)
	}
}

func TestCarryQuestionWhileRecoveryPending(t *testing.T) {
	ctx := t.Context()
	release := make(chan struct{})
	e, g, id := carryEnv(t, "- [ ] 1\n",
		chtCalls(chtCall("s", "start_swarm", swmCall)),
		chtCalls(chtCall("q", "ask_user", `{"questions":[{"question":"Continue?","kind":"text"}]}`)))
	g.set(swmGate(release, carryNeedsHuman))
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	q := e.card(id, 1)
	close(release)
	swmWaitRun(e, id, 1, history.RunFinished)
	e.must(e.svc.SetModel(ctx, id, "missing"))
	err := e.svc.Answer(ctx, id, q.ID, []chat.Answer{{Text: "yes"}})
	st := e.open(id)
	if err == nil || st.Follow.Code != "turn_failed" || len(st.Pending) != 1 {
		t.Fatalf("answer: %v, code=%q", err, st.Follow.Code)
	}
}

// Старая запись не подтверждает ни исходный предел, ни параметры гейта.
func TestCarryRejectLegacyJudgeRetry(t *testing.T) {
	ctx := t.Context()
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("reported"))
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "busy", PaidCalls: 2}, nil
	})
	var called atomic.Bool
	g.sel = func(context.Context, run.SelectSpec) (*run.RunReport, error) {
		called.Store(true)
		return nil, errors.New("unexpected judge call")
	}
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.ended(id, 2)
	before := e.open(id)
	r := before.Swarm.Runs[0]
	if r.RecoveryGate == "" {
		t.Fatal("expected original judge conditions")
	}
	r.RecoveryGate = ""
	e.must(e.store.UpdateRun(ctx, r))
	err := e.svc.ReselectSwarm(ctx, id, r.ID)
	after := e.open(id)
	if err == nil || !strings.Contains(err.Error(), "original gate") || called.Load() || after.Swarm.Runs[0].State != history.RunFinished || after.Follow.Spent != before.Follow.Spent || after.Follow.Reserved != 0 {
		t.Fatalf("unprotected retry: err=%v called=%t state=%+v", err, called.Load(), after.Follow)
	}
}
