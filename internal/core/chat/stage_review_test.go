package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
)

type taskReviewStub struct {
	calls   []string
	sha     string
	timeout int
}

func (s *taskReviewStub) Run(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
	s.calls = append(s.calls, q.Profile.Name)
	r := executor.ExecResult{InputTokens: 5, OutputTokens: 2}
	if s.timeout == len(s.calls) {
		r.TimedOut = true
		return r, context.DeadlineExceeded
	}
	if !strings.Contains(q.Prompt, "+change") || strings.Contains(q.Prompt, "uncommitted") {
		return r, os.ErrInvalid
	}
	r.StructuredOutput, _ = json.Marshal(review.RequiredReport{SHA: s.sha, Model: q.Profile.Model, Verdict: "approve", Findings: []review.Finding{}})
	return r, nil
}

func TestReviewTaskLifecycle(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	stub := &taskReviewStub{timeout: 2}
	limit := config.ReviewLimit(0)
	profiles := map[string]config.Profile{"a": {Family: "one", Model: "model-a", Lane: config.LanePaid}, "b": {Family: "two", Model: "model-b", Lane: config.LanePaid}}
	e := chtNew(t, chtNewStand(t, chtSteps()), func(o *chat.Options) {
		o.Reviewer = stub
		base := o.Config
		o.Config = func(dir string) (*config.Config, error) {
			cfg, err := base(dir)
			for name, p := range profiles {
				cfg.Profiles[name] = p
			}
			return cfg, err
		}
		o.App = func() (config.AppSettings, error) {
			st := config.Stage{ID: "review", Review: &config.ReviewStage{Reviewers: []string{"a", "b"}, MaxCalls: limit}}
			return config.AppSettings{StageProfiles: map[string]config.StageProfile{"mr": {Stages: []config.Stage{st}}}}, nil
		}
	})
	remote := t.TempDir()
	readyGit(t, remote, "init", "--bare", "-q")
	git := func(a ...string) string { return readyGit(t, e.root, a...) }
	git("init", "-q")
	e.write("file", "base\n")
	git("add", ".")
	git("commit", "-qm", "base")
	id := e.create()
	settings := chat.TaskSettings{Title: "test", Profile: "mr", RemoteURL: remote, Branch: "test", Paths: []string{"file"}}
	e.must(e.svc.SaveTask(ctx, id, settings))
	check := func(status string) chat.StageReadiness {
		t.Helper()
		v, err := e.svc.TaskPanel(ctx, id)
		e.must(err)
		if v.Ready.Status != status {
			t.Fatalf("want %s, got %+v", status, v.Ready)
		}
		settings = v.Active
		return v.Ready.Stages[0]
	}
	check(chat.Blocked)
	run := func(only bool) error { return e.svc.ReviewTask(ctx, id, settings.Ref, "review", only) }
	if run(false) == nil {
		t.Fatal("no consent")
	}
	settings.AllowExternal = true
	e.must(e.svc.SaveTask(ctx, id, settings))
	check(chat.Incomplete)
	e.write("file", "change1\n")
	git("commit", "-qam", "update")
	stub.sha = git("rev-parse", "HEAD")
	git("update-ref", "refs/remotes/origin/test", stub.sha)
	manual, err := e.svc.TaskReadiness(ctx, id)
	e.must(err)
	if !manual.ExternalChanges {
		t.Fatal("missing external changes")
	}
	if run(false) == nil || len(stub.calls) > 0 {
		t.Fatal("local ref accepted")
	}
	git("push", "-q", remote, "HEAD:refs/heads/test")
	e.write("file", "uncommitted")
	e.must(run(true))
	if len(stub.calls) != 0 || check(chat.Incomplete).PushChecked == "" {
		t.Fatal("push check")
	}
	e.must(run(false))
	if v := check(chat.Incomplete); v.Calls != 2 || !slices.Equal(v.MissingReviewers, []string{"b"}) {
		t.Fatal(v)
	}
	u := e.open(id)
	if u.Usage.Paid.Calls != 2 || u.Usage.Paid.InputTokens != 10 || u.Usage.Paid.OutputTokens != 4 || u.Accounting.Models["b"].OutputTokens != 2 {
		t.Fatal(u.Usage, u.Accounting)
	}
	e.must(run(false))
	check(chat.Complete)
	if !slices.Equal(stub.calls, []string{"a", "b", "b"}) {
		t.Fatal(stub.calls)
	}
	readyGit(t, remote, "--git-dir="+remote, "update-ref", "refs/heads/test", settings.BaseSHA)
	check(chat.Complete)
	if run(true) == nil {
		t.Fatal("moved remote")
	}
	check(chat.Incomplete)
	e.write("file", "change2\n")
	git("commit", "-qam", "fix")
	stub.sha = git("rev-parse", "HEAD")
	git("push", "-q", remote, "HEAD:refs/heads/test")
	if v := check(chat.Blocked); !strings.Contains(v.Reason, "3 of 4") || run(false) == nil || len(stub.calls) != 3 {
		t.Fatal(v)
	}
	// Оставшийся вызов нельзя потратить на половину пары.
	if v := check(chat.Blocked); v.Calls != 3 || len(v.MissingReviewers) != 2 {
		t.Fatal(v)
	}
	limit = 5
	e.must(e.svc.SaveTask(ctx, id, settings))
	check(chat.Incomplete)
	e.must(run(false))
	if v := check(chat.Complete); v.Calls != 5 || len(stub.calls) != 5 {
		t.Fatal(v)
	}
	settings.Branch = "other"
	e.must(e.svc.SaveTask(ctx, id, settings))
	if v := check(chat.Blocked); settings.AllowExternal || v.PushSHA != "" || len(v.Reports) != 0 {
		t.Fatal(v)
	}
	settings.Branch = "test"
	e.must(e.svc.SaveTask(ctx, id, settings))
	check(chat.Blocked)
	settings.AllowExternal = true
	limit = 10
	e.must(e.svc.SaveTask(ctx, id, settings))
	if v := check(chat.Incomplete); len(v.Reports) > 0 {
		t.Fatal(v)
	}
	for _, p := range []config.Profile{{Family: "x", Lane: config.LaneFree}, {Lane: config.LanePaid}, {Model: "other", Family: "two", Lane: config.LanePaid}} {
		profiles["a"] = p
		check(chat.Blocked)
		if run(false) == nil {
			t.Fatal("invalid reviewer")
		}
	}
	delete(profiles, "a")
	check(chat.Blocked)
	profiles["a"] = config.Profile{Family: "one", Model: "m", Lane: config.LanePaid}
	for _, f := range []string{"One", "other"} {
		turn, err := e.store.StartTurnWithFamily(ctx, id, "gone", true, f)
		e.must(err)
		e.must(e.store.FinishTurn(ctx, id, turn.Number, history.TurnDone, ""))
	}
	if v := check(chat.Blocked); !strings.Contains(v.Reason, "cross-family") {
		t.Fatal(v)
	}
	e.must(e.store.SaveRunAuthors(ctx, id, 3, []string{"z", ""}))
	e.must(e.store.AcceptRunAuthors(ctx, id, 3))
	if v := check(chat.Blocked); !strings.Contains(v.Reason, "run 3") {
		t.Fatal(v)
	}
}

func TestTaskTurnIncludesCurrentAuthor(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps(chtText("ok"))), func(o *chat.Options) {
		o.Reviewer = &taskReviewStub{}
		base := o.Config
		o.Config = func(dir string) (*config.Config, error) {
			c, err := base(dir)
			local := c.Profiles["local"]
			local.Family = "one"
			c.Profiles["local"] = local
			for _, name := range []string{"one", "two"} {
				c.Profiles[name] = config.Profile{Family: name, Model: name, Lane: config.LanePaid}
			}
			return c, err
		}
	})
	id := e.create()
	stageTask(e, id, config.Stage{ID: "review", Review: &config.ReviewStage{Reviewers: []string{"one", "two"}}})
	rvtTurn(e, id, 1, "start", 0)
	if !strings.Contains(e.transcript(id), "cross-family") {
		t.Fatal(e.transcript(id))
	}
}
