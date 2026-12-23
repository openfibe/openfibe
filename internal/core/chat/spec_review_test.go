package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
)

type specStub struct {
	prompts []string
	reject  int
	after   func()
}

func (s *specStub) Run(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
	s.prompts = append(s.prompts, q.Prompt)
	if s.after != nil {
		s.after()
	}
	files, err := os.ReadDir(q.WorkDir)
	sha := regexp.MustCompile(`snapshot sha "([a-f0-9]+)"`).FindStringSubmatch(q.Prompt)
	if err != nil || len(files) != 0 || !q.IsolatedReview || !q.RequireModel || len(sha) != 2 {
		return executor.ExecResult{}, errors.New("bad request")
	}
	rep := review.RequiredReport{Model: q.Profile.Model, SHA: sha[1], Verdict: "approve", Findings: []review.Finding{}}
	if len(s.prompts) == s.reject {
		rep.Verdict = "concerns"
		rep.Findings = []review.Finding{{File: "a.go", Line: 1, Severity: "Important", Text: "missing API"}}
	}
	raw, _ := json.Marshal(rep)
	return executor.ExecResult{ResponseModel: q.Profile.Model, StructuredOutput: raw, InputTokens: 8}, nil
}

func reviewOptions(o *chat.Options, stub *specStub) {
	oldApp, oldCfg := o.App, o.Config
	o.Reviewer = stub
	o.App = func() (config.AppSettings, error) {
		var a config.AppSettings
		var err error
		if oldApp != nil {
			a, err = oldApp()
		}
		a.SpecReview = &config.ReviewStage{Reviewers: []string{"spec1", "spec2"}}
		return a, err
	}
	o.Config = func(dir string) (*config.Config, error) {
		cfg, err := oldCfg(dir)
		if err != nil {
			return cfg, err
		}
		for _, name := range []string{"spec1", "spec2"} {
			cfg.Profiles[name] = config.Profile{Kind: config.KindAPI, Model: name, Lane: config.LanePaid, Family: name}
		}
		return cfg, nil
	}
}

func (e *chtEnv) enableReviewed(ctx context.Context, id, change string, limit int, profile string, selected int64) error {
	if err := e.svc.EnableFollow(ctx, id, change, limit, profile, selected); err != nil {
		return err
	}
	v, err := e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: change, Authors: []string{"human"}})
	if err != nil {
		return err
	}
	return e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot)
}

func TestSpecReviewAutomaticDispatch(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "implement_spec", `{"change":"demo"}`)), chtText("done")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] change API\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	git := swmGit(e)
	id := e.create()
	git("branch", "-f", "dev", "HEAD")
	e.must(e.store.RecordPlanAuthor(ctx, id, "demo", "family-a"))
	e.send(id, "openspec apply")
	e.ended(id, 1)
	e.wait(id, 1, "automatic review", func(ev chat.Event) bool {
		if ev.Kind != chat.EventTask {
			return false
		}
		v, err := e.svc.SpecStatus(ctx, id)
		return err == nil && v.State == "approved"
	})
	e.open(id)
	v, err := e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.State != "approved" || v.Change != "demo" || v.Branch != "dev" || v.Spent != 2 || len(stub.prompts) != 2 {
		t.Fatal(v, e.transcript(id))
	}
}

func TestSpecReviewRetryStale(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("retry", "implement_spec", `{"change":"demo"}`)), chtText("done")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] change API\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	swmGit(e)
	id := e.create()
	v, err := e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: "demo", Authors: []string{"human"}})
	e.must(err)
	file := filepath.Join(wtTree(e, id).Root, carryFile)
	e.must(os.Remove(file))
	if e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot) == nil || len(stub.prompts) != 0 {
		t.Fatal("missing input accepted")
	}
	wtWrite(t, file, "- [ ] change API\n")
	e.send(id, "retry demo")
	e.wait(id, 1, "retry", func(ev chat.Event) bool {
		if ev.Kind != chat.EventTask {
			return false
		}
		got, err := e.svc.SpecStatus(ctx, id)
		return err == nil && got.State == "approved" && got.Spent == 2
	})
}

func TestSpecReviewCancelWithQueue(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] change API\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	swmGit(e)
	id := e.create()
	v, err := e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: "demo", Authors: []string{"human"}})
	e.must(err)
	stub.after = func() {
		e.send(id, "openspec apply other")
		current, err := e.svc.SpecStatus(ctx, id)
		e.must(err)
		if current.Change != "demo" || current.State != "checking" {
			t.Fatal(current)
		}
		e.must(e.svc.CancelSpec(ctx, id, current.Revision))
		e.send(id, "queued after cancellation")
	}
	if e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot) == nil || len(stub.prompts) != 1 {
		t.Fatal("cancelled pair continued")
	}
	if got := e.open(id); len(got.Queue) != 2 || len(got.Turns) != 0 {
		t.Fatal(got.Queue, got.Turns)
	}
}

func TestSpecReviewConflict(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{reject: 2}
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps(chtCalls(chtCall("w", "write_file", `{"path":"edited","content":"ok"}`)), chtText("done"))), func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] change API\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go and a_test.go")
	e.write("a_test.go", "package x\n")
	git := swmGit(e)
	old := e.create()
	e.write("a.go", "package x // replaced API\n")
	git("commit", "-qam", "B")
	in := chat.SpecSelection{Change: "demo", Authors: []string{"human"}}
	if _, err := e.svc.PreviewSpec(ctx, old, in); err == nil || !strings.Contains(err.Error(), "update the chat") {
		t.Fatal(err)
	}
	id := e.create()
	v, err := e.svc.PreviewSpec(ctx, id, in)
	e.must(err)
	if len(stub.prompts) != 0 || e.svc.ReviewSpec(ctx, id, "wrong") == nil {
		t.Fatal("consent")
	}
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	v, err = e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.State != "fix" || v.Spent != 2 || len(stub.prompts) != 2 || !strings.Contains(stub.prompts[1], "replaced API") {
		t.Fatal(v)
	}
	root := wtTree(e, id).Root
	wtWrite(t, filepath.Join(root, carryFile), "- [x] change API\n")
	if _, err = e.svc.PreviewSpec(ctx, id, in); err == nil {
		t.Fatal("checkbox accepted")
	}
	wtWrite(t, filepath.Join(root, carryFile), "- [ ] migrate new API\n")
	v, err = e.svc.PreviewSpec(ctx, id, in)
	e.must(err)
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	v, err = e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.State != "approved" || v.Spent != 4 || !strings.Contains(stub.prompts[3], "missing API") {
		t.Fatal(v)
	}
	e.send(id, "continue")
	e.ended(id, 1)
	if _, err = e.svc.ProposeSwarm(ctx, id, "other method"); err == nil {
		t.Fatal("direct approval reused for swarm")
	}
	if _, err = os.Stat(filepath.Join(root, "edited")); err != nil {
		t.Fatal(err, e.transcript(id))
	}
}

func TestSpecReviewInvalidation(t *testing.T) {
	for _, tc := range []string{"cancel", "branch", "files", "secret", "symlink", "commit"} {
		t.Run(tc, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			stub := &specStub{}
			e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), func(o *chat.Options) { reviewOptions(o, stub) })
			wtWrite(t, e.path(carryFile), "- [ ] 1\n")
			wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
			git := swmGit(e)
			id := e.create()
			tr := wtTree(e, id)
			in := chat.SpecSelection{Change: "demo", Authors: []string{"human"}}
			if tc == "secret" {
				in.Extra = []string{".env"}
				wtWrite(t, filepath.Join(tr.Root, ".env"), "key")
			}
			if tc == "symlink" {
				file := filepath.Join(tr.Root, carryFile)
				e.must(os.Remove(file))
				e.must(os.Symlink(e.path(carryFile), file))
			}
			v, err := e.svc.PreviewSpec(ctx, id, in)
			if tc == "secret" || tc == "symlink" {
				if err == nil || len(stub.prompts) != 0 {
					t.Fatal("unsafe preview")
				}
				return
			}
			e.must(err)
			if tc == "commit" {
				file := filepath.Join(tr.Root, carryFile)
				wtWrite(t, file, "- [ ] fix API\n")
				plan, err := e.svc.CommitPlan(ctx, id, "")
				e.must(err)
				wtWrite(t, file, "- [ ] altered\n")
				if _, err = e.svc.CommitPlan(ctx, id, plan.Token); err == nil {
					t.Fatal("changed preview")
				}
				plan, err = e.svc.CommitPlan(ctx, id, "")
				e.must(err)
				result, err := e.svc.CommitPlan(ctx, id, plan.Token)
				e.must(err)
				if result.Commit == "" || len(stub.prompts) != 0 {
					t.Fatal(result)
				}
				return
			}
			stub.after = func() {
				switch tc {
				case "cancel":
					current, e1 := e.svc.SpecStatus(ctx, id)
					e.must(e1)
					e.must(e.svc.CancelSpec(ctx, id, current.Revision))
				case "files":
					wtWrite(t, filepath.Join(tr.Root, "new.go"), "package x")
				case "branch":
					git("commit", "--allow-empty", "-qm", "B")
				}
			}
			if err = e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot); err == nil {
				t.Fatal("stale approval")
			}
			v, err = e.svc.SpecStatus(ctx, id)
			e.must(err)
			if len(stub.prompts) != 1 || v.Spent != 1 || v.Reserved != 0 || v.State == "approved" {
				t.Fatal(v)
			}
		})
	}
}

func TestSpecReviewBeforeDispatch(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("w", "write_file", `{"path":"unapproved","content":"bad"}`), chtCall("t", "terminal", `{"command":"touch bypass"}`)), chtText("stop")))
	e, g, _ := wtEnv(t, st, func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] 1\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	git := swmGit(e)
	id := e.create()
	root := wtTree(e, id).Root
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	e.must(e.svc.SendRouted(ctx, id, "auto", "openspec apply", nil))
	e.ended(id, 1)
	if e.svc.SendRouted(ctx, id, "local", "continue", nil) == nil {
		t.Fatal("fast local selected")
	}
	if _, err := e.svc.ProposeSwarm(ctx, id, "implement A"); err == nil {
		t.Fatal("unapproved run")
	}
	for _, file := range []string{"unapproved", "bypass"} {
		if _, err := os.Stat(filepath.Join(root, file)); !os.IsNotExist(err) {
			t.Fatal(file, err)
		}
	}
	in := chat.SpecSelection{Change: "demo", Method: "swarm", Authors: []string{"human"}}
	wtWrite(t, filepath.Join(root, "a.go"), "package edited")
	if _, err := e.svc.PreviewSpec(ctx, id, in); err == nil {
		t.Fatal("uncommitted evidence accepted")
	}
	wtWrite(t, filepath.Join(root, "a.go"), "package x\n")
	v, err := e.svc.PreviewSpec(ctx, id, in)
	e.must(err)
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	r, err := e.svc.ProposeSwarm(ctx, id, "implement A")
	e.must(err)
	git("commit", "--allow-empty", "-qm", "integrate B")
	if err = e.svc.ConfirmSwarm(ctx, id, r.ID); err == nil || len(g.calls()) != 0 || len(stub.prompts) != 2 {
		t.Fatal("late base change", err)
	}
}

func TestSpecReviewCarryRestart(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{reject: 2}
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps(carryCheck(1, "fixed"), chtText("done"))), func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] original\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	swmGit(e)
	id := e.create()
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	v, err := e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.Pending == nil || v.State != "fix" || e.open(id).Follow.Enabled() {
		t.Fatal(v)
	}
	wtWrite(t, filepath.Join(wtTree(e, id).Root, carryFile), "- [ ] fixed\n")
	e.restart()
	v, err = e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.Pending == nil || v.Spent != 2 {
		t.Fatal(v)
	}
	plan, err := e.svc.CommitPlan(ctx, id, "")
	e.must(err)
	_, err = e.svc.CommitPlan(ctx, id, plan.Token)
	e.must(err)
	if len(stub.prompts) != 2 || e.open(id).Follow.Enabled() {
		t.Fatal("plan commit started work")
	}
	v, err = e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: "demo", Authors: []string{"human"}})
	e.must(err)
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	f := carryWait(e, id)
	if f.Code != "finalization_blocked" || f.Closed != 1 || f.Spent != 1 || len(stub.prompts) != 4 {
		t.Fatal(f)
	}
}

func TestSpecReviewDeniedCommandKeepsPendingApproval(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("cmd", "terminal", `{"command":"touch changed"}`)), chtText("stopped")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] check\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	swmGit(e)
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAsk))
	v, err := e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: "demo", Authors: []string{"human"}})
	e.must(err)
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	e.send(id, "go")
	card := e.card(id, 1)
	e.must(e.svc.Decide(ctx, id, card.ID, chat.Decision{}))
	e.ended(id, 1)
	v, err = e.svc.SpecStatus(ctx, id)
	e.must(err)
	if v.State != "approved" {
		t.Fatal(v.State, e.transcript(id))
	}
}

func TestSpecReviewPendingQueue(t *testing.T) {
	ctx := t.Context()
	stub := &specStub{}
	st := chtNewStand(t, chtSteps(chtText("received"), carryCheck(1, "check"), chtText("done")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) { reviewOptions(o, stub) })
	wtWrite(t, e.path(carryFile), "- [ ] check\n")
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	swmGit(e)
	id := e.create()
	e.must(e.svc.EnableFollow(ctx, id, "demo", 40, "", 0))
	if err := e.svc.Send(ctx, id, "openspec apply other"); err == nil {
		t.Fatal("pending request replaced")
	}
	v, err := e.svc.PreviewSpec(ctx, id, chat.SpecSelection{Change: "demo", Authors: []string{"human"}})
	e.must(err)
	stub.after = func() { stub.after = nil; e.must(e.svc.Send(ctx, id, "queued text")) }
	e.must(e.svc.ReviewSpec(ctx, id, v.Latest().Snapshot))
	f := carryWait(e, id)
	if f.Code != "finalization_blocked" || f.Closed != 1 || len(stub.prompts) != 2 || !strings.Contains(e.transcript(id), "queued text") {
		t.Fatal(f, e.transcript(id))
	}
}

func TestSpecReviewRemovedInputsAndPlanDeletion(t *testing.T) {
	ctx := t.Context()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	for name, body := range map[string]string{
		carryFile: "- [ ] 1\n", "openspec/changes/demo/proposal.md": "Review UpdateAPI and a.go",
		"openspec/changes/demo/design.md":         "old plan",
		"openspec/changes/demo/specs/api/spec.md": "delta",
		"openspec/specs/api/spec.md":              "requirement", "api.go": "package x // UpdateAPI",
	} {
		wtWrite(t, e.path(name), body)
	}
	swmGit(e)
	id := e.create()
	root := wtTree(e, id).Root
	in := chat.SpecSelection{Change: "demo", Authors: []string{"human"}, Method: "swarm"}
	for _, name := range []string{"openspec/specs/api/spec.md", "api.go"} {
		e.must(os.Remove(filepath.Join(root, name)))
		if _, err := e.svc.PreviewSpec(ctx, id, in); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatal(name, err)
		}
		wtGit(e, root)("restore", "--", name)
	}
	e.must(os.Remove(filepath.Join(root, "openspec/changes/demo/design.md")))
	shown, err := e.svc.CommitPlan(ctx, id, "")
	e.must(err)
	if !strings.Contains(shown.Diff, "-old plan") {
		t.Fatal(shown)
	}
	_, err = e.svc.CommitPlan(ctx, id, shown.Token)
	e.must(err)
}
