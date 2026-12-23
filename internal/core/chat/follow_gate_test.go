package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/skills"
)

type carrySandbox struct {
	swmSandbox
	started   chan string
	cancelled chan struct{}
	release   chan struct{}
}

func (b carrySandbox) Run(ctx context.Context, root, name string, args ...string) (proc.Result, error) {
	data, e := os.ReadFile(filepath.Join(root, "fix"))
	if e != nil {
		return proc.Result{}, e
	}
	b.started <- string(data)
	select {
	case <-ctx.Done():
		close(b.cancelled)
		return proc.Result{}, ctx.Err()
	case <-b.release:
		return proc.Result{}, nil
	}
}
func (b carrySandbox) wait(t *testing.T, want string) {
	t.Helper()
	select {
	case v := <-b.started:
		if v != want {
			t.Fatalf("gate checked %q, want %q", v, want)
		}
	case <-time.After(chtWait):
		t.Fatal("missing gate")
	}
}
func TestFollowGateConcurrency(t *testing.T) {
	for _, action := range []string{"pause", "off", "stop", "revert", "message"} {
		t.Run(action, func(t *testing.T) {
			ctx := t.Context()
			b := carrySandbox{started: make(chan string, 2), cancelled: make(chan struct{}), release: make(chan struct{})}
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"),
				chtCalls(chtCall("fix", "write_file", `{"path":"fix","content":"first"}`)), carryCheck(1, "1", "fix"), chtText("checked"),
				chtCalls(chtCall("update", "edit_file", `{"path":"fix","old_string":"first","new_string":"second"}`), chtCall("c2", "commit_step", `{"paths":["fix"],"message":"update"}`)), chtText("updated")))
			e, g, _ := wtEnv(t, st, func(o *chat.Options) {
				o.Sandbox = func(context.Context, *config.Config) (sandbox.Env, error) { return b, nil }
			})
			wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
			wtWrite(t, e.path(carryFile), "- [ ] 1\n")
			swmGit(e)
			id := e.create()
			g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
				info := b.Info()
				return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, GateCmd: "check", GateTimeoutSec: 90, Sandbox: &info}, nil
			})
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			b.wait(t, "first")
			switch action {
			case "message":
				e.send(id, "update the fix")
				e.ended(id, 3)
				close(b.release)
				b.wait(t, "second")
				if f := carryWait(e, id); f.State != "paused" || f.Code != "finalization_blocked" || f.Results[0].Commit != wtGit(e, wtTree(e, id).Root)("rev-parse", "HEAD") {
					t.Fatal(f)
				}
				return
			case "pause":
				e.must(e.svc.ControlFollow(ctx, id, "pause", 0))
				close(b.release)
				e.wait(id, 1, "paused gate", func(ev chat.Event) bool {
					return ev.Follow != nil && ev.Follow.State == "paused" && ev.Follow.Recovery != nil && ev.Follow.Recovery.Passed
				})
				e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
				if f := e.open(id).Follow; f.State != "paused" || f.Code != "finalization_blocked" || f.Spent != 2 {
					t.Fatal(f)
				}
				return
			case "off":
				e.must(e.svc.ControlFollow(ctx, id, "off", 0))
			case "stop":
				e.must(e.svc.Stop(ctx, id))
			case "revert":
				_, err := e.svc.Revert(ctx, id, wtUser(e, id)[0].ID, history.RevertDialog, nil, nil)
				e.must(err)
			}
			select {
			case <-b.cancelled:
			case <-time.After(chtWait):
				t.Fatal("gate not cancelled")
			}
			state := e.open(id)
			if len(state.Follow.Results) > 0 || state.Follow.State == "active" || action == "revert" && state.Follow.Code != "reverted" || action == "stop" && state.Follow.Code != "stopped" {
				t.Fatal(state.Follow)
			}
		})
	}
}

func TestFollowStopBetweenTurns(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var pause atomic.Bool
	st := chtNewStand(t, func(n int, r chtRequest) chtReply { pause.Store(true); return chtText("waiting") })
	e, _, _ := wtEnv(t, st, func(o *chat.Options) {
		o.SkillRoots = func(string) []skills.Root {
			if pause.Swap(false) {
				close(entered)
				<-release
			}
			return nil
		}
	})
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	wtWrite(t, e.path(carryFile), "- [ ] 1\n")
	swmGit(e)
	id := e.create()
	e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
	select {
	case <-entered:
	case <-time.After(chtWait):
		close(release)
		t.Fatal("missing continuation")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- e.svc.Stop(t.Context(), id) }()
	select {
	case err := <-stopped:
		close(release)
		e.must(err)
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("stop blocked")
	}
	if f := e.open(id).Follow; f.Code != "stopped" || f.Spent != 1 || len(st.all()) != 1 {
		t.Fatal(f)
	}
}
