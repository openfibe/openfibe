package chat_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
)

func stageTask(e *chtEnv, id string, st config.Stage) history.Task {
	t := e.t
	task, err := e.store.CreateTask(t.Context(), id, "test", history.TaskPolicy{Profile: "local", Policy: readyJSON(t, readyPolicy(st, ""))})
	e.must(err)
	return task
}

func TestCommandStage(t *testing.T) {
	for _, tc := range []struct {
		name, mode, perm, input, state, status string
		argv                                   []string
		mins                                   int
	}{
		{"plan", chat.ModePlan, "", `{"id":"full"}`, "", chat.Incomplete, nil, 0},
		{"substitution", "", "", `{"id":"full","command":"true"}`, "", chat.Incomplete, nil, 0},
		{"unknown", "", "", `{"id":"other"}`, "", chat.Incomplete, nil, 0},
		{"nonzero", "", chat.PermAllow, `{"id":"full"}`, "failed", chat.Incomplete, []string{"false"}, 0},
		{"timeout", "", chat.PermAllow, `{"id":"full"}`, "timeout", chat.Incomplete, []string{"sleep", "1"}, 0},
		{"profile timeout", "", chat.PermAllow, `{"id":"full"}`, "passed", chat.Complete, []string{"sleep", "0.3"}, 40},
		{"denied", "", chat.PermDeny, `{"id":"full"}`, "denied", chat.Blocked, []string{"touch", "no"}, 0},
		{"changed", "", chat.PermAllow, `{"id":"full"}`, "failed", chat.Incomplete, []string{"touch", "new"}, 0},
		{"arguments", "", chat.PermAllow, `{"id":"full"}`, "passed", chat.Complete, []string{"test", "-f", "a b; touch injected"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(chtCall("s", "run_stage", tc.input)), chtText("done"))), func(o *chat.Options) { o.CommandTimeout = 150 * time.Millisecond })
			id := e.create()
			readyWrite(t, e.root, "sub/a b; touch injected", "a")
			if tc.mode != "" {
				e.must(e.svc.SetMode(ctx, id, tc.mode))
			}
			if tc.perm != "" {
				e.must(e.svc.SetPermissions(ctx, id, tc.perm))
			}
			if tc.argv == nil {
				tc.argv = []string{"go", "version"}
			}
			task := stageTask(e, id, config.Stage{ID: "full", Command: tc.argv, Dir: "sub", TimeoutMin: tc.mins})
			rvtTurn(e, id, 1, "check", 0)
			rows, err := e.store.StageAttempts(ctx, id, task.ID)
			e.must(err)
			r, err := e.svc.TaskReadiness(ctx, id)
			e.must(err)
			if r.Status != tc.status || (tc.state == "" && len(rows) != 0) || (tc.state != "" && (len(rows) != 1 || rows[0].State != tc.state)) {
				t.Fatalf("%+v %+v %s", r, rows, e.transcript(id))
			}
			if tc.name == "changed" && !slices.Equal(r.Stages[0].ChangedFiles, []string{"sub/new"}) {
				t.Fatal(r)
			}
			if tc.name == "nonzero" {
				var v chat.StageResult
				e.must(json.Unmarshal(rows[0].Result, &v))
				if v.ExitCode == nil || *v.ExitCode != 1 {
					t.Fatal(v)
				}
			}
		})
	}
}

func TestStageMCPResume(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			var c *clEnv
			var x *cxEnv
			if kind == "claude" {
				c = clNew(t, fakeScript{Runs: [][]fakeStep{{step("", call("s", "run_stage", `{"id":"full"}`)), step("done")}, {step("again")}, {step("new")}}}, nil)
			} else {
				x = cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-s", "run_stage", `{"id":"full"}`)}}, codextest.Reply{Text: "done"}), cxText("again"), cxText("new")}}, fakeScript{}, nil)
				c = x.clEnv
			}
			st := config.Stage{ID: "full", Command: []string{"go", "version"}}
			stageTask(c.chtEnv, c.id, st)
			rvtTurn(c.chtEnv, c.id, 1, "test", 0)
			r, err := c.svc.TaskReadiness(t.Context(), c.id)
			c.must(err)
			if r.Status != chat.Complete {
				t.Fatal(r, c.transcript(c.id))
			}
			rvtTurn(c.chtEnv, c.id, 2, "repeat", 0)
			st.ID = "next"
			stageTask(c.chtEnv, c.id, st)
			rvtTurn(c.chtEnv, c.id, 3, "new", 0)
			if x == nil {
				runs := c.runs()
				if len(runs) != 3 || !slices.Contains(runs[1].Args, "--resume") || slices.Contains(runs[2].Args, "--resume") || !strings.Contains(runs[1].Stdin, "required stages passed") {
					t.Fatal(runs)
				}
			} else if len(x.sent("thread/start")) != 2 || len(x.sent("thread/resume")) != 1 {
				t.Fatal(x.sent("thread/start"))
			}
		})
	}
}

func TestStageDeniedOncePerTurn(t *testing.T) {
	t.Parallel()
	call := func(key string) chtReply { return chtCalls(chtCall(key, "run_stage", `{"id":"full"}`)) }
	e, id := rvtEnv(t, call("first"), call("second"), chtText("done"))
	task := stageTask(e, id, config.Stage{ID: "full", Command: []string{"touch", "no"}})
	e.send(id, "check")
	card := e.card(id, 1)
	e.must(e.svc.Decide(t.Context(), id, card.ID, chat.Decision{}))
	e.ended(id, 1)
	rows, err := e.store.StageAttempts(t.Context(), id, task.ID)
	e.must(err)
	if len(rows) != 1 || rows[0].State != "denied" {
		t.Fatal(rows)
	}
}

func TestStagePreservesOutputOnSnapshotError(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, id := rvtEnv(t, chtCalls(chtCall("s", "run_stage", `{"id":"full"}`)), chtText("done"))
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	readyGit(t, e.root, "init", "-q")
	e.write("special", "initial")
	readyGit(t, e.root, "add", "special")
	readyGit(t, e.root, "commit", "-qm", "base")
	e.write("script", "echo marker-from-command\nmv special original && mkfifo special\n")
	stageTask(e, id, config.Stage{ID: "full", Command: []string{"sh", "script"}})
	rvtTurn(e, id, 1, "check", 0)
	transcript := e.transcript(id)
	if !strings.Contains(transcript, "marker-from-command") || !strings.Contains(transcript, "unsupported file type") {
		t.Fatal(transcript)
	}
}
