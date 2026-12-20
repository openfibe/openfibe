package chat_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

func TestTaskPanelBoundaries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(chtCall("check", "run_stage", `{"id":"check"}`)), chtText("done"))), func(o *chat.Options) {
		o.App = func() (config.AppSettings, error) {
			return config.AppSettings{Instructions: "secret-global-rules", StageProfiles: map[string]config.StageProfile{"local": {RequireFullRules: true, Stages: []config.Stage{{ID: "check", Command: []string{"go", "version"}}}}}}, nil
		}
	})
	git := func(a ...string) string { return readyGit(t, e.root, a...) }
	git("init", "-q")
	e.write("f", "base")
	git("add", ".")
	git("commit", "-qm", "base")
	id := e.create()
	a := chat.TaskSettings{Title: "first", Profile: "local", Paths: []string{"../outside"}}
	if e.svc.SaveTask(ctx, id, a) == nil {
		t.Fatal("invalid path")
	}
	a.Paths = []string{"src"}
	e.must(e.svc.SaveTask(ctx, id, a))
	panel := func(want string) chat.TaskPanel {
		t.Helper()
		v, err := e.svc.TaskPanel(ctx, id)
		e.must(err)
		if v.Ready.Status != want {
			t.Fatalf("want %s: %+v", want, v)
		}
		return v
	}
	a = panel(chat.Blocked).Active
	e.write("AGENTS.md", strings.Repeat("secret-rule", 7000))
	panel(chat.Blocked)
	e.write("AGENTS.md", "secret-rule")
	snap, err := e.svc.Instructions(ctx, id)
	e.must(err)
	raw, err := json.Marshal(snap)
	e.must(err)
	if strings.Contains(string(raw), "secret-") {
		t.Fatal(string(raw))
	}
	e.write("f", "other")
	git("commit", "-qam", "out")
	rvtTurn(e, id, 1, "check", 0)
	v := panel(chat.Incomplete)
	if len(v.Ready.ExtraPaths) != 1 || v.Ready.Stages[0].Status != chat.Complete {
		t.Fatal(v)
	}
	a.Paths = []string{"f"}
	e.must(e.svc.SaveTask(ctx, id, a))
	v = panel(chat.Complete)
	if v.Active.BaseSHA != a.BaseSHA || v.Active.Ref.Version != 2 || e.svc.SaveTask(ctx, id, a) == nil {
		t.Fatal(v)
	}
	e.must(e.svc.SaveTask(ctx, id, chat.TaskSettings{Title: "next", Profile: "local"}))
	b := panel(chat.Incomplete).Active
	e.must(e.svc.SelectTask(ctx, id, a.Ref.TaskID))
	v = panel(chat.Complete)
	e.must(e.svc.CloseTask(ctx, id, v.Active.Ref))
	if panel(chat.Unassessed).Tasks[0].FinalStatus != chat.Complete {
		t.Fatal(v)
	}
	e.must(e.svc.SelectTask(ctx, id, b.Ref.TaskID))
	b.Profile = ""
	e.must(e.svc.SaveTask(ctx, id, b))
	panel(chat.Unassessed)
}

func TestTaskClosedPlanRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	call := func(id string) chtReply { return chtCalls(chtCall(id, "run_stage", `{"id":"full"}`)) }
	e := chtNew(t, chtNewStand(t, chtSteps(call("first"), chtText("done"), call("retry"), chtText("done"))), func(o *chat.Options) { o.CommandTimeout = 250 * time.Millisecond })
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	e.write(".gitignore", "quick\n")
	e.write("suite", "#!/bin/sh\nif [ ! -f quick ]; then sleep 3; fi\n")
	e.must(os.Chmod(e.path("suite"), 0755))
	const plan = "openspec/changes/example/tasks.md"
	readyWrite(t, e.root, plan, "- [ ] tests")
	stageTask(e, id, config.Stage{ID: "full", Command: []string{"./suite"}})
	if got := rvtTurn(e, id, 1, "test", 0); got.State != history.TurnDone {
		t.Fatal(got)
	}
	e.write(plan, "- [x] tests")
	v, err := e.svc.TaskPanel(ctx, id)
	e.must(err)
	if v.Ready.Status != chat.Incomplete || v.Ready.Stages[0].Outcome != "timeout" {
		t.Fatal(v)
	}
	e.write("quick", "yes")
	rvtTurn(e, id, 2, "retry", 0)
	v, err = e.svc.TaskPanel(ctx, id)
	e.must(err)
	if v.Ready.Status != chat.Complete || !strings.Contains(e.transcript(id), "stage full: command timed out") {
		t.Fatal(v, e.transcript(id))
	}
}

func TestApplyRefreshesTask(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id, run, git := swmApplyEnv(t, swmWinner)
	st := config.Stage{ID: "check", Command: []string{"go", "test"}}
	p := readyPolicy(st, git("rev-parse", "HEAD"))
	p.InitialInputs = readyCapture(t, e.root).Hash
	task, err := e.store.CreateTask(ctx, id, "job", history.TaskPolicy{Profile: "local", Policy: readyJSON(t, p)})
	e.must(err)
	pass := readyPass(t, st, p.InitialInputs)
	pass.SessionID = id
	pass.TaskID = task.ID
	a, err := e.store.StartStageAttempt(ctx, pass)
	e.must(err)
	e.must(e.store.FinishStageAttempt(ctx, id, a.ID, pass.State, pass.Result))
	before, err := e.svc.TaskReadiness(ctx, id)
	e.must(err)
	if before.Status != chat.Complete {
		t.Fatal(before)
	}
	_, err = e.svc.ApplySwarm(ctx, id, run.ID)
	e.must(err)
	e.wait(id, 1, "task refresh", func(ev chat.Event) bool { return ev.Kind == chat.EventTask })
	after, err := e.svc.TaskReadiness(ctx, id)
	e.must(err)
	if after.Status != chat.Incomplete || after.ExternalChanges || len(after.Authors) == 0 {
		t.Fatal(after)
	}
}
