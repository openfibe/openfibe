package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/timing"
)

func localFixture(t *testing.T, check string, replies ...chtReply) (*chtEnv, *chtStand, string, string) {
	st := chtNewStand(t, chtSteps(replies...))
	e, _, _ := wtEnv(t, st, nil)
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		p := cfg.Profiles["local"]
		p.Lane = config.LaneFree
		cfg.Profiles["local"] = p
		cfg.Toolchain = &config.ToolchainConfig{Name: "custom", Check: check, Tests: []string{"**/*.test.ts"}}
		return cfg, err
	}
	e.restart()
	e.write("History.css", "width: 20%;\n")
	swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	v = viewTree(e, id, "create", v.Token)
	e.must(e.svc.SetPermissions(context.Background(), id, chat.PermAllow))
	return e, st, id, v.Root
}

func localReplies() []chtReply {
	return []chtReply{
		chtText(`{"kind":"style","reason":"single style","safe":true,"files":["History.css"]}`),
		chtText(`{"action":"read_file","path":"History.css"}`),
		chtText(`{"action":"edit_file","path":"History.css","old_string":"20%","new_string":"100%"}`),
		chtText(`{"action":"done"}`),
	}
}

func TestLocalHistory(t *testing.T) {
	ctx := context.Background()
	e, st, id, dir := localFixture(t, "grep -q 100 History.css", localReplies()...)
	e.must(os.Chmod(filepath.Join(dir, "History.css"), 0600))
	e.must(e.svc.SendRouted(ctx, id, "auto", "make the History title full width", nil))
	turn := e.ended(id, 1)
	state := e.open(id)
	if len(state.Local) != 1 {
		t.Fatalf("local attempt missing: %+v, messages %v", turn, state.Messages)
	}
	a := state.Local[0]
	if turn.Paid || a.State != "ready" || a.Responses != 3 || a.SelectionResponses != 1 || len(st.all()) != 4 || len(state.Swarm.Runs) != 0 || state.Usage.PaidTurns != 0 {
		t.Fatalf("%+v %+v", turn, a)
	}
	file := filepath.Join(dir, "History.css")
	if wtRead(t, file) != "width: 20%;\n" {
		t.Fatal("premature edit")
	}
	if _, err := e.svc.ApplyLocal(ctx, id, 1, "wrong"); err == nil {
		t.Fatal("accepted changed patch")
	}
	e.restart()
	e.must(e.svc.SetMode(ctx, id, chat.ModeBuild))
	other := filepath.Join(dir, "unrelated.txt")
	wtWrite(t, other, "temporary edit")
	if _, err := e.svc.ApplyLocal(ctx, id, 1, a.Checksum); err == nil || e.open(id).Local[0].State != "ready" {
		t.Fatal("temporary change invalidated patch")
	}
	e.must(os.Remove(other))
	_, err := e.svc.ApplyLocal(ctx, id, 1, a.Checksum)
	e.must(err)
	info, err := os.Stat(file)
	e.must(err)
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	if wtRead(t, file) != "width: 100%;\n" || wtRead(t, filepath.Join(e.root, "History.css")) != "width: 20%;\n" {
		t.Fatal("wrong copy")
	}
	if _, err = e.svc.ApplyLocal(ctx, id, 1, a.Checksum); err == nil {
		t.Fatal("duplicate apply")
	}
}

func TestLocalFailure(t *testing.T) {
	ctx := context.Background()
	e, st, id, _ := localFixture(t, "exit 1", localReplies()...)
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust history style", nil))
	if got := e.ended(id, 1); got.State != history.TurnFailed {
		t.Fatal(got)
	}
	a := e.open(id).Local[0]
	if !strings.Contains(a.Error, "check failed") || a.State != "failed" || len(st.all()) != 4 {
		t.Fatal(a)
	}
	if _, err := e.svc.ApplyLocal(ctx, id, 1, a.Checksum); err == nil {
		t.Fatal("failed patch")
	}
}

func TestLocalManualRefuses(t *testing.T) {
	for _, answer := range []string{"invalid", `{"kind":"ordinary","safe":false}`, `{"kind":"style","safe":true,"reason":"x","files":["../file.css"]}`} {
		e, st, id, _ := localFixture(t, "true", chtText(answer))
		if err := e.svc.SendRouted(context.Background(), id, "local", "task", nil); err == nil || len(st.all()) != 1 || len(e.open(id).Turns) != 0 {
			t.Fatal(err)
		}
	}
}

func TestLocalBoundaries(t *testing.T) {
	cases := []struct{ name, command string }{
		{"untouched", "touch extra.txt"},
		{"replaced", "echo wrong > History.css"},
		{"link", "rm History.css && ln -s a.go History.css"},
		{"removed", "rm History.css"},
		{"protected", "echo bad > go.mod"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e, _, id, dir := localFixture(t, c.command, localReplies()...)
			e.must(e.svc.SendRouted(context.Background(), id, "local", "adjust History", nil))
			if v := e.ended(id, 1); v.State != history.TurnFailed {
				t.Fatalf("%+v", v)
			}
			if wtRead(t, filepath.Join(dir, "History.css")) != "width: 20%;\n" {
				t.Fatal("changed chat copy")
			}
		})
	}
}

func TestLocalUnknownFallsBackOnce(t *testing.T) {
	ctx := context.Background()
	e, st, id, _ := localFixture(t, "true", chtText(`{"kind":"ordinary","safe":false}`), chtText("ordinary result"))
	e.must(e.svc.SendRouted(ctx, id, "auto", "why is History truncated?", nil))
	if v := e.ended(id, 1); v.State != history.TurnDone || len(st.all()) != 2 || len(e.open(id).Local) != 1 || e.open(id).Local[0].State != "chat" {
		t.Fatal(v)
	}
}

func TestLocalLimit(t *testing.T) {
	replies := localReplies()[:1]
	for i := 0; i < 15; i++ {
		replies = append(replies, chtText(`{"action":"read_file","path":"History.css"}`))
	}
	e, st, id, _ := localFixture(t, "true", replies...)
	e.must(e.svc.SendRouted(context.Background(), id, "local", "adjust History", nil))
	if v := e.ended(id, 1); v.State != history.TurnFailed || len(st.all()) != 16 || !strings.Contains(v.Reason, "15 replies") {
		t.Fatal(v, len(st.all()))
	}
}

func TestLocalDeniedAndPlan(t *testing.T) {
	ctx := context.Background()
	e, st, id, dir := localFixture(t, "true", localReplies()...)
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	if err := e.svc.SendRouted(ctx, id, "local", "edit", nil); err == nil || len(st.all()) > 0 {
		t.Fatal(err)
	}
	e.must(e.svc.SetMode(ctx, id, chat.ModeBuild))
	if err := e.svc.SendRouted(ctx, id, "local", "edit", []chat.ImageInput{{Name: "image.png"}}); err == nil || len(st.all()) > 0 {
		t.Fatal(err)
	}
	e.must(e.svc.SetPermissions(ctx, id, chat.PermDeny))
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
	if v := e.ended(id, 1); v.State != history.TurnFailed || !strings.Contains(v.Reason, "denied") {
		t.Fatal(v)
	}
	wtWrite(t, filepath.Join(dir, "History.css"), "dirty")
	if err := e.svc.SendRouted(ctx, id, "local", "edit", nil); err == nil || len(st.all()) != 4 {
		t.Fatal(err, len(st.all()))
	}
}

func TestLocalQueueAndStop(t *testing.T) {
	ctx := context.Background()
	hold := make(chan struct{})
	defer close(hold)
	replies := localReplies()
	replies[1].hold = hold
	e, st, id, _ := localFixture(t, "true", replies[0], replies[1], replies[0])
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
	e.wait(id, 1, "local edit", func(ev chat.Event) bool { return ev.Agent != nil && strings.Contains(ev.Agent.Action, "local edit") })
	for tries := 0; len(st.all()) < 2 && tries < 500; tries++ {
		time.Sleep(10 * time.Millisecond)
	}
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust History again", nil))
	q := e.open(id).Queue
	if len(q) != 1 {
		t.Fatal(q)
	}
	e.must(e.svc.Unqueue(ctx, id, q[0].ID))
	e.must(e.svc.Stop(ctx, id))
	if v := e.ended(id, 1); v.State != history.TurnStopped || len(st.all()) != 3 {
		t.Fatal(v)
	}
	if a := e.open(id).Local; len(a) != 2 || a[0].State != "cancelled" || a[1].State != "cancelled" {
		t.Fatal(a)
	}
}

func TestLocalAndFullSwarmHistory(t *testing.T) {
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(localReplies()...))
	e, g, _ := wtEnv(t, st, nil)
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		free, paid := cfg.Profiles["local"], cfg.Profiles["other"]
		free.Lane, paid.Lane = config.LaneFree, config.LanePaid
		cfg.Profiles["local"], cfg.Profiles["other"] = free, paid
		cfg.Toolchain = &config.ToolchainConfig{Name: "custom", Check: "grep -q 100 History.css", Tests: []string{"**/*.test.ts"}}
		return cfg, err
	}
	e.restart()
	e.write("History.css", "width: 20%;\n")
	swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	viewTree(e, id, "create", v.Token)
	e.must(e.svc.SetModel(ctx, id, "other"))
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	const task = "make History titles full width"
	e.must(e.svc.SendRouted(ctx, id, "auto", task, nil))
	if turn := e.ended(id, 1); turn.Paid || turn.State != history.TurnDone {
		t.Fatal(turn)
	}
	result := e.open(id)
	if result.Session.Model != "other" || len(result.Local) != 1 || len(g.calls()) != 0 || len(result.Local[0].Checks) != 1 || len(st.all()) != 4 || result.Usage.Paid.Calls != 0 {
		t.Fatal(result.Session, result.Local, result.Usage)
	}
	release := make(chan struct{})
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		s.OnTiming(&timing.Summary{Requested: 3, Busy: 1, Waiting: 2, Limit: 1, Source: "fallback"})
		return swmGate(release, swmReady)(ctx, s)
	})
	full := swmPropose(e, id, task)
	if full.Base != result.Local[0].Base || len(g.calls()) != 0 {
		t.Fatal(full)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, full.ID))
	e.wait(id, 1, "timing", func(ev chat.Event) bool { return ev.RunEvent != nil && ev.RunEvent.Timing != nil })
	active := e.open(id)
	close(release)
	if active.Swarm.Progress.Timing.Waiting != 2 {
		t.Fatal(active.Swarm.Progress)
	}
	done := swmWaitRun(e, id, full.ID, history.RunFinished)
	if done.PaidCalls != 3 || len(g.calls()) != 1 || g.calls()[0].Request != task || len(st.all()) != 4 {
		t.Fatal(done)
	}
}

func TestLocalCheckAndApply(t *testing.T) {
	for _, name := range []string{"sandbox", "policy", "restart", "foreign"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			e, _, id, dir := localFixture(t, "grep -q 100 History.css", localReplies()...)
			if name == "sandbox" {
				box := &prmBox{}
				box.set(true)
				orig := e.options
				opts := box.options(t)
				e.options = func(o *chat.Options) {
					if orig != nil {
						orig(o)
					}
					opts(o)
				}
				e.restart()
				e.must(e.svc.SetPermissions(ctx, id, chat.PermSandbox))
			}
			e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
			if v := e.ended(id, 1); v.State != history.TurnDone {
				t.Fatal(v.Reason)
			}
			a := e.open(id).Local[0]
			file := filepath.Join(dir, "History.css")
			if name == "policy" {
				p := readyPolicy(config.Stage{ID: "review", Review: &config.ReviewStage{Reviewers: []string{"a", "b"}, MaxCalls: 2}}, a.Base)
				p.InitialInputs = readyCapture(t, dir).Hash
				_, err := e.store.CreateTask(ctx, id, "review", history.TaskPolicy{Profile: "local", Policy: readyJSON(t, p)})
				e.must(err)
				active, ok, err := e.store.ActiveTask(ctx, id)
				e.must(err)
				if !ok || active.Policy.Profile == "" {
					t.Fatal("bad fixture")
				}
				_, err = e.svc.ApplyLocal(ctx, id, 1, a.Checksum)
				if err == nil {
					t.Errorf("applied under new review policy: %q", wtRead(t, file))
				}
			} else if name == "restart" || name == "foreign" {
				repo, err := snapshot.Open(ctx, filepath.Join(filepath.Dir(e.db), "snapshots"), dir)
				e.must(err)
				before, err := repo.Take(ctx, "refs/fibe/"+id, a.Files)
				e.must(err)
				a.BeforeTree = before.Tree
				a.ApplyMessage = e.open(id).Messages[0].ID
				a.State = "applying"
				e.must(e.store.SaveLocal(ctx, id, a))
				want, state := "width: 20%;\n", "interrupted"
				written := "width: 100%;\n"
				if name == "foreign" {
					want, state, written = "other", "conflict", "other"
				}
				wtWrite(t, file, written)
				e.restart()
				if v := e.open(id).Local[0]; v.State != state || wtRead(t, file) != want {
					t.Fatal(v, wtRead(t, file))
				}
			}
		})
	}
}
func TestLocalQueueSettings(t *testing.T) {
	ctx := t.Context()
	hold := make(chan struct{})
	defer func() {
		if hold != nil {
			close(hold)
		}
	}()
	r := localReplies()
	r[1].hold = hold
	e, st, id, _ := localFixture(t, "true", r[0], r[1], r[0], r[2], r[3], chtText("received"))
	e.must(e.svc.SendRouted(ctx, id, "local", "first", nil))
	for i := 0; i < 500 && len(st.all()) < 2; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	e.must(e.svc.SendRouted(ctx, id, "local", "queued", nil))
	e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
	close(hold)
	hold = nil
	if v := e.ended(id, 1); v.State != history.TurnDone {
		t.Fatal(v.Reason)
	}
	e.wait(id, 1, "settings", func(ev chat.Event) bool { return strings.Contains(ev.Notice, "local task settings changed") })
	e.must(e.svc.Send(ctx, id, "ordinary"))
	if v := e.ended(id, 2); v.State != history.TurnDone {
		t.Fatal(v)
	}
	if q := e.open(id).Queue; len(q) > 0 || len(st.all()) != 6 {
		t.Fatal(q, len(st.all()))
	}
}

func TestLocalPreservesSkill(t *testing.T) {
	e, st, id, _ := localFixture(t, "true", chtText("ok"))
	root := t.TempDir()
	chtSkill(t, root, "layout", "triggers: [History]\n", "layout rules")
	orig := e.options
	e.options = func(o *chat.Options) {
		orig(o)
		o.SkillRoots = func(repo string) []skills.Root { return []skills.Root{{Label: "test", Dir: root}} }
	}
	e.restart()
	if err := e.svc.SendRouted(t.Context(), id, "local", "adjust History", nil); err == nil {
		t.Fatal("skill skipped")
	}
	e.must(e.svc.SendRouted(t.Context(), id, "auto", "adjust History", nil))
	e.ended(id, 1)
	if len(st.all()) != 1 || !strings.Contains(st.all()[0].last(), "layout rules") {
		t.Fatal(st.all())
	}
}

func TestLocalEarlyFallback(t *testing.T) {
	for _, name := range []string{"dirty", "unavailable", "plan", "no-copy"} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			e, st, id, dir := localFixture(t, "true", chtText("answer"))
			switch name {
			case "dirty":
				wtWrite(t, filepath.Join(dir, "History.css"), "local change")
			case "unavailable":
				e.load = e.config
				e.restart()
			case "no-copy":
				e = chtNew(t, st, nil)
				id = e.create()
			case "plan":
				e.must(e.svc.SetMode(ctx, id, chat.ModePlan))
			}
			e.must(e.svc.SendRouted(ctx, id, "auto", "adjust History", nil))
			if turn := e.ended(id, 1); turn.State != history.TurnDone || len(st.all()) != 1 {
				t.Fatal(turn)
			}
			e.restart()
			s := e.open(id)
			if name == "plan" {
				if len(s.Local) != 0 {
					t.Fatal(s.Local)
				}
				return
			}
			if len(s.Local) != 1 || s.Local[0].MessageID != s.Messages[0].ID || s.Local[0].State != "chat" || s.Local[0].Reason == "" {
				t.Fatal(s.Local)
			}
		})
	}
}

func TestLocalRecoverTwoFiles(t *testing.T) {
	for _, firstWritten := range []bool{false, true} {
		ctx := t.Context()
		answers := []chtReply{
			chtText(`{"kind":"style","safe":true,"reason":"one component","files":["History.tsx","History.css"]}`),
			chtText(`{"action":"read_file","path":"History.tsx"}`),
			chtText(`{"action":"edit_file","path":"History.tsx","old_string":"small","new_string":"wide"}`),
		}
		answers = append(answers, localReplies()[1:]...)
		e, _, id, dir := localFixture(t, "true", answers...)
		paths := []string{filepath.Join(dir, "History.tsx"), filepath.Join(dir, "History.css")}
		wtWrite(t, paths[0], "small\n")
		git := wtGit(e, dir)
		git("add", "History.tsx")
		git("commit", "-qm", "component")
		e.must(e.svc.SendRouted(ctx, id, "local", "widen history", nil))
		if turn := e.ended(id, 1); turn.State != history.TurnDone {
			t.Fatal(turn)
		}
		a := e.open(id).Local[0]
		if len(a.Files) != 2 {
			t.Fatal(a.Files)
		}
		repo, err := snapshot.Open(ctx, filepath.Join(filepath.Dir(e.db), "snapshots"), dir)
		e.must(err)
		before, err := repo.Take(ctx, "refs/fibe/"+id, a.Files)
		e.must(err)
		a.BeforeTree, a.ApplyMessage, a.State = before.Tree, e.open(id).Messages[0].ID, "applying"
		e.must(e.store.SaveLocal(ctx, id, a))
		for _, path := range paths {
			e.must(os.Remove(path))
		}
		if firstWritten {
			wtWrite(t, paths[0], "wide\n")
		}
		for range 2 {
			e.restart()
			if v := e.open(id).Local[0]; v.State != "interrupted" || wtRead(t, paths[0]) != "small\n" || wtRead(t, paths[1]) != "width: 20%;\n" {
				t.Fatal(v)
			}
		}
	}
}

func TestLocalTemporaryReadFailure(t *testing.T) {
	ctx := t.Context()
	e, _, id, dir := localFixture(t, "true", localReplies()...)
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust history style", nil))
	e.ended(id, 1)
	a := e.open(id).Local[0]
	file := filepath.Join(dir, "History.css")
	e.must(os.Chmod(file, 0))
	defer func() { e.must(os.Chmod(file, 0600)) }()
	if _, err := os.ReadFile(file); err == nil {
		t.Skip("privileged reader")
	}
	if _, err := e.svc.ApplyLocal(ctx, id, 1, a.Checksum); err == nil || e.open(id).Local[0].State != "ready" {
		t.Fatal(err)
	}
	e.must(os.Chmod(file, 0600))
	_, err := e.svc.ApplyLocal(ctx, id, 1, a.Checksum)
	e.must(err)
}

func TestLocalLateWriterAndStagedRecovery(t *testing.T) {
	for _, kind := range []string{"writer", "staged"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			e, _, id, dir := localFixture(t, "true", localReplies()...)
			e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
			e.ended(id, 1)
			a := e.open(id).Local[0]
			file := filepath.Join(dir, "History.css")
			fd, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0)
			e.must(err)
			_, err = e.svc.ApplyLocal(ctx, id, 1, a.Checksum)
			e.must(err)
			a = e.open(id).Local[0]
			saved := filepath.Join(dir, ".fibe", a.ExchangeDir, "0")
			if kind == "writer" {
				_, err = fd.WriteString("new user text")
				e.must(err)
				e.must(fd.Close())
				if !strings.HasSuffix(wtRead(t, saved), "new user text") {
					t.Fatal("late edit lost")
				}
				return
			}
			e.must(fd.Close())
			// Моделируем границу после обмена до записи действия.
			if _, err = os.Stat(saved + ".new"); err != nil {
				t.Fatal(err)
			}
			a.State = "applying"
			e.must(e.store.SaveLocal(ctx, id, a))
			git := wtGit(e, dir)
			git("add", "History.css")
			e.restart()
			if e.open(id).Local[0].State != "conflict" || wtRead(t, file) != "width: 100%;\n" || wtRead(t, saved) != "width: 20%;\n" || git("diff", "--name-only") != "" {
				t.Fatal("staged copy changed")
			}
		})
	}
}

func TestLocalCancelFallback(t *testing.T) {
	ctx := t.Context()
	hold := make(chan struct{})
	defer close(hold)
	first := chtText("first")
	first.hold = hold
	e, st, id, _ := localFixture(t, "true", first, chtText(`{"kind":"ordinary","reason":"question"}`))
	e.send(id, "first")
	for i := 0; len(st.all()) < 1 && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	e.must(e.svc.SendRouted(ctx, id, "auto", "why", nil))
	q := e.open(id).Queue
	if len(q) != 1 {
		t.Fatal(q)
	}
	e.must(e.svc.Unqueue(ctx, id, q[0].ID))
	e.must(e.svc.Stop(ctx, id))
	e.restart()
	v := e.open(id).Local
	if len(v) != 1 || v[0].State != "cancelled" || v[0].SelectionResponses != 1 || v[0].MessageID != 0 {
		t.Fatal(v)
	}
}

func TestLocalUndeliveredFallback(t *testing.T) {
	for _, state := range []string{"interrupted", "failed"} {
		t.Run(state, func(t *testing.T) {
			ctx := t.Context()
			hold := make(chan struct{})
			defer close(hold)
			first := chtText("busy")
			first.hold = hold
			replies := []chtReply{chtText(`{"kind":"ordinary","reason":"question"}`)}
			if state == "interrupted" {
				replies = append([]chtReply{first}, replies...)
			}
			e, st, id, _ := localFixture(t, "true", replies...)
			if state == "interrupted" {
				e.send(id, "first")
				for i := 0; len(st.all()) < 1 && i < 500; i++ {
					time.Sleep(10 * time.Millisecond)
				}
				e.must(e.svc.SendRouted(ctx, id, "auto", "why", nil))
				if len(e.open(id).Queue) != 1 {
					t.Fatal("not queued")
				}
			} else {
				e.must(e.svc.SetModel(ctx, id, "missing"))
				if err := e.svc.SendRouted(ctx, id, "auto", "why", nil); err == nil {
					t.Fatal("unavailable model accepted")
				}
			}
			e.restart()
			v := e.open(id).Local
			if len(v) != 1 || !v[0].ChatFallback || v[0].State != state || v[0].MessageID != 0 || v[0].SelectionResponses != 1 {
				t.Fatal(v)
			}
		})
	}
}

func TestLocalPendingIndexRelease(t *testing.T) {
	ctx := t.Context()
	e, _, id, dir := localFixture(t, "true", localReplies()...)
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
	e.ended(id, 1)
	a := e.open(id).Local[0]
	a.State, a.ExchangeDir, a.IndexPending = "conflict", "local-apply-retry", true
	a.ApplyMessage = e.open(id).Messages[0].ID
	e.must(e.store.SaveLocal(ctx, id, a))
	gitDir := wtGit(e, dir)("rev-parse", "--absolute-git-dir")
	lock := filepath.Join(gitDir, "index.lock")
	wtWrite(t, lock, "OpenFibe "+a.ExchangeDir)
	info, err := os.Stat(gitDir)
	e.must(err)
	e.must(os.Chmod(gitDir, 0500))
	defer func() { e.must(os.Chmod(gitDir, info.Mode().Perm())) }()
	e.restart()
	if os.Geteuid() != 0 && !e.open(id).Local[0].IndexPending {
		t.Fatal("lost index recovery marker")
	}
	e.must(os.Chmod(gitDir, info.Mode().Perm()))
	e.restart()
	if _, err = os.Lstat(lock); !os.IsNotExist(err) || e.open(id).Local[0].IndexPending {
		t.Fatal("index still locked", err)
	}
}

func TestLocalForeignIndexMarker(t *testing.T) {
	ctx := t.Context()
	e, _, id, dir := localFixture(t, "true", localReplies()...)
	e.must(e.svc.SendRouted(ctx, id, "local", "adjust History", nil))
	e.ended(id, 1)
	a := e.open(id).Local[0]
	a.State, a.ExchangeDir, a.IndexPending = "applying", "local-apply-existing", false
	a.BeforeTree = "before"
	a.ApplyMessage = e.open(id).Messages[0].ID
	e.must(e.store.SaveLocal(ctx, id, a))
	gitDir := wtGit(e, dir)("rev-parse", "--absolute-git-dir")
	marker := filepath.Join(gitDir, "index.lock")
	wtWrite(t, marker, "foreign")
	for range 2 {
		e.restart()
		if got := e.open(id).Local[0]; got.State != "conflict" || got.IndexPending || wtRead(t, marker) != "foreign" {
			t.Fatal(got)
		}
	}
}
