package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
)

type archiveStub struct {
	specStub
	heads []string
}

func (a *archiveStub) Run(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
	if q.IsolatedReview {
		return a.specStub.Run(ctx, q)
	}
	sha := regexp.MustCompile(`sha "([a-f0-9]+)"`).FindStringSubmatch(q.Prompt)
	if len(sha) != 2 {
		return executor.ExecResult{}, os.ErrInvalid
	}
	a.heads = append(a.heads, sha[1])
	v := review.RequiredReport{Model: q.Profile.Model, SHA: sha[1], Verdict: "approve", Findings: []review.Finding{}}
	if len(a.heads) == 1 {
		v.Verdict = "concerns"
		v.Findings = []review.Finding{{File: "a.go", Line: 1, Severity: "Important", Text: "test the correction"}}
	}
	raw, _ := json.Marshal(v)
	return executor.ExecResult{ResponseModel: q.Profile.Model, StructuredOutput: raw}, nil
}

func TestArchiveFollowMerge(t *testing.T) {
	ctx := t.Context()
	stub := &archiveStub{}
	stage := func(name string) chtReply { return chtCalls(chtCall(name, "run_stage", `{"id":"`+name+`"}`)) }
	st := chtNewStand(t, chtSteps(carryCheck(1, "1"), chtText("checked"), stage("tests"), chtText("tested"), stage("review"), chtText("reviewed"),
		chtCalls(chtCall("fix", "write_file", `{"path":"a.go","content":"package x // corrected"}`), chtCall("commit", "commit_step", `{"paths":["a.go"],"message":"correct"}`)), chtText("fixed"),
		stage("tests"), chtText("tested"), stage("review"), chtText("reviewed")))
	e, _, _ := wtEnv(t, st, func(o *chat.Options) {
		reviewOptions(o, &stub.specStub)
		o.Reviewer = stub
		load := o.Config
		o.Config = func(root string) (*config.Config, error) {
			c, err := load(root)
			p := c.Profiles["local"]
			p.Family = "author"
			c.Profiles["local"] = p
			return c, err
		}
		app := o.App
		o.App = func() (config.AppSettings, error) {
			a, err := app()
			a.StageProfiles = map[string]config.StageProfile{"finish": {Stages: []config.Stage{{ID: "tests", Command: []string{"true"}}, {ID: "review", Review: a.SpecReview}}}}
			return a, err
		}
	})
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	wtWrite(t, e.path(carryFile), "- [ ] 1\n")
	git := swmGit(e)
	git("branch", "-M", "main")
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	e.must(e.svc.SaveTask(ctx, id, chat.TaskSettings{Title: "demo", Profile: "finish", Paths: []string{"."}, LocalReview: true, AllowExternal: true}))
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	f := carryWait(e, id)
	if f.Phase != "archive" || len(stub.heads) != 4 || stub.heads[0] == stub.heads[3] {
		t.Fatal(f, stub.heads, e.transcript(id))
	}
	base := t.TempDir()
	bin := filepath.Join(base, "bin", "openspec.js")
	wtWrite(t, filepath.Join(base, "package.json"), `{"name":"@fission-ai/openspec","version":"1.0"}`)
	wtWrite(t, bin, `#!/bin/sh
set -eu
if [ "$1" = validate ]; then
  echo '{"items":[{"id":"demo","type":"change","valid":true,"issues":[]}]}'
else
  mkdir -p openspec/changes/archive
  mv openspec/changes/demo "openspec/changes/archive/$(date +%F)-demo"
fi
`)
	e.must(os.Chmod(bin, 0700))
	cli, err := e.svc.ArchiveCLI(ctx, id, bin, "/bin/sh", "")
	e.must(err)
	_, err = e.svc.ArchiveCLI(ctx, id, bin, "/bin/sh", cli.Digest)
	e.must(err)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	e.wait(id, 1, "archive", func(ev chat.Event) bool {
		return ev.Follow != nil && (ev.Follow.State == "done" || ev.Follow.State == "paused" && !strings.Contains(ev.Follow.Reason, "select and confirm"))
	})
	f = e.open(id).Follow
	if f.State != "done" || f.Archive == nil || f.Archive.Approved != stub.heads[3] || len(stub.heads) != 4 {
		t.Fatal(f)
	}
	// Процесс завершился между перемоткой и записью done.
	f.State, f.Code = "paused", "restarted"
	e.must(e.store.SaveFollow(ctx, id, f))
	e.restart()
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	f = e.open(id).Follow
	if f.State != "done" || len(stub.heads) != 4 {
		t.Fatal(f)
	}
	preview, err := e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	if preview.Branch != "main" || preview.Token == "" {
		t.Fatal(preview)
	}
	if _, err = e.svc.CleanupCopy(ctx, id, ""); err == nil {
		t.Fatal("unmerged archive offered for cleanup")
	}
	git("branch", "dev", f.Archive.Approved)
	if _, err = e.svc.MergeArchive(ctx, id, preview.Token); err == nil {
		t.Fatal("stale preview")
	}
	diverged, err := e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	if diverged.Branch != "dev" || diverged.Current != f.Archive.Approved || diverged.Token != "" {
		t.Fatal(diverged)
	}
	git("branch", "-f", "dev", "main")
	git("switch", "--detach")
	detached, err := e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	if detached.Branch != "dev" || detached.Token != "" {
		t.Fatal(detached)
	}
	git("switch", "dev")
	preview, err = e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	if preview.Branch != "dev" || preview.Token == "" {
		t.Fatal(preview)
	}
	e.write("local-only", "draft")
	if _, err = e.svc.MergeArchive(ctx, id, preview.Token); err == nil {
		t.Fatal("local edits overwritten")
	}
	if git("rev-parse", "HEAD") != preview.Expected || e.read("local-only") != "draft" {
		t.Fatal("changed source")
	}
	e.must(os.Remove(e.path("local-only")))
	preview, err = e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	var conflict string
	for _, name := range strings.Split(git("ls-tree", "-r", "--name-only", preview.Commit), "\n") {
		if strings.HasPrefix(name, "openspec/changes/archive/") {
			conflict = name
			break
		}
	}
	if conflict == "" {
		t.Fatal("missing archive")
	}
	wtWrite(t, e.path(".git/info/exclude"), "openspec/changes/archive/\n")
	wtWrite(t, e.path(conflict), "ignored")
	if _, err = e.svc.MergeArchive(ctx, id, preview.Token); err == nil || !strings.Contains(err.Error(), "ignored") || e.read(conflict) != "ignored" {
		t.Fatal(err)
	}
	e.must(os.Remove(e.path(conflict)))
	hook := e.path(".git/hooks/post-merge")
	wtWrite(t, hook, "#!/bin/sh\ntouch unexpected-hook\n")
	e.must(os.Chmod(hook, 0700))
	preview, err = e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	merged, err := e.svc.MergeArchive(ctx, id, preview.Token)
	e.must(err)
	again, err := e.svc.MergeArchive(ctx, id, "")
	e.must(err)
	if !again.Merged || again.Token != "" {
		t.Fatal(again)
	}
	if !merged.Merged || git("rev-parse", "HEAD") != f.Archive.Commit || git("status", "--porcelain") != "" {
		t.Fatal(merged)
	}
}

func TestArchivePreflightBeforePaidStages(t *testing.T) {
	for _, tc := range []struct{ why, want string }{
		{"base", "chat base"}, {"profile", "require a command"}, {"paths", "expand the task paths"},
	} {
		t.Run(tc.why, func(t *testing.T) {
			ctx := t.Context()
			e, _, id := carryEnv(t, "- [ ] 1\n", carryCheck(1, "1"), chtText("checked"))
			tree := wtTree(e, id)
			paths := []string{"."}
			stages := []config.Stage{{ID: "tests", Command: []string{"true"}}, {ID: "review", Review: &config.ReviewStage{Reviewers: []string{"spec1", "spec2"}}}}
			base := tree.Base
			switch tc.why {
			case "base":
				base = strings.Repeat("0", len(base))
			case "profile":
				stages = stages[:1]
			case "paths":
				paths = []string{carryFile}
			}
			p := chat.TaskPolicyData{BaseSHA: base, AllowExternal: true, LocalReview: true, Profile: config.StageProfile{Stages: stages}}
			task, err := e.store.CreateTask(ctx, id, "finish", history.TaskPolicy{Profile: "checks", Paths: paths, Policy: readyJSON(t, p)})
			e.must(err)
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			f := carryWait(e, id)
			rows, err := e.store.StageAttempts(ctx, id, task.ID)
			e.must(err)
			if f.Code != "finalization_blocked" || !strings.Contains(f.Reason, tc.want) || len(rows) != 0 || f.Spent != 1 {
				t.Fatal(f, rows)
			}
		})
	}
}
