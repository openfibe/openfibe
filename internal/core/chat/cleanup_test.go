package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/runs"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestFinishCopy(t *testing.T) {
	for _, method := range []string{"merge", "patch"} {
		t.Run(method, func(t *testing.T) {
			ctx := t.Context()
			e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtCalls(chtCall("a", "apply_swarm", `{"run_id":1}`)), carryCheck(1, "1", "a.go"), chtText("next"))
			tr := wtTree(e, id)
			git := wtGit(e, e.root)
			copyGit := wtGit(e, tr.Root)
			git("config", "user.name", "tester")
			git("config", "user.email", "tester@localhost")
			g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
				if err := swmBranch(s.RepoRoot, s.BaseRef, s.TaskID, map[string][]byte{"a.go": []byte("package x // solution\n")}); err != nil {
					return nil, err
				}
				r, err := swmReady(ctx, s)
				r.BaseSHA = s.BaseRef
				r.BranchSHA = copyGit("rev-parse", r.Branch)
				r.WinnerIndex = 1
				r.Candidates = []swarm.CandidateResult{{Index: 1}}
				raw, _ := json.Marshal(r)
				wtWrite(t, filepath.Join(r.RunDir, "report.json"), string(raw))
				wtWrite(t, filepath.Join(r.RunDir, "c1.patch"), "patch")
				return r, err
			})
			e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
			legacyCompletion(e, id)
			e.must(e.svc.SetDraft(ctx, id, "draft"))
			r := swmRuns(e, id)[0]
			if _, err := e.svc.CleanupCopy(ctx, id, ""); err == nil {
				t.Fatal("unmerged")
			}
			if method == "merge" {
				copyGit("merge", "--no-edit", "fibe/"+r.TaskID)
				copyGit("mv", "openspec/changes/demo", "openspec/changes/archived")
				copyGit("commit", "-qm", "archive")
				git("merge", "--ff-only", tr.Branch)
			} else {
				transfer := func() { v := viewTree(e, id, "preview", ""); viewTree(e, id, "apply", v.Token) }
				transfer()
				if _, err := e.svc.CleanupCopy(ctx, id, ""); err == nil {
					t.Fatal("uncommitted")
				}
				git("add", carryFile)
				git("commit", "-qm", "partial")
				if _, err := e.svc.CleanupCopy(ctx, id, ""); err == nil || !strings.Contains(err.Error(), "a.go") {
					t.Fatal(err)
				}
				git("commit", "-qam", "transfer")
				copyGit("mv", "a.go", "b.go")
				copyGit("commit", "-qm", "rename")
				if _, err := e.svc.CleanupCopy(ctx, id, ""); err == nil {
					t.Fatal("new work")
				}
				transfer()
				git("add", "-A")
				git("commit", "-qm", "second")
			}
			v, err := e.svc.CleanupCopy(ctx, id, "")
			e.must(err)
			if v.Method != method || method == "merge" && len(v.Delete) != 2 || method == "patch" && len(v.Delete) > 0 {
				t.Fatal(v)
			}
			wtWrite(t, filepath.Join(tr.Root, ".fibe", "profiles.yaml"), "local")
			if _, err = e.svc.CleanupCopy(ctx, id, v.Token); err == nil {
				t.Fatal("stale preview")
			}
			e.must(os.Remove(filepath.Join(tr.Root, ".fibe", "profiles.yaml")))
			if _, err = e.svc.CleanupCopy(ctx, id, v.Token); err == nil {
				t.Fatal("replay")
			}
			v, err = e.svc.CleanupCopy(ctx, id, "")
			e.must(err)
			e.write("unrelated", "staged")
			git("add", "unrelated")
			index := git("write-tree")
			done, err := e.svc.CleanupCopy(ctx, id, v.Token)
			e.must(err)
			if !done.Complete || !done.Removed || done.Error != "" {
				t.Fatal(done)
			}
			wtGone(t, tr.Path)
			if git("write-tree") != index || e.read("unrelated") != "staged" {
				t.Fatal("source changed")
			}
			if kept := git("branch", "--list", "fibe/*"); (kept == "") != (method == "merge") {
				t.Fatal(kept)
			}
			e.restart()
			st := e.open(id)
			if !st.Cleanup.Complete || st.Session.Draft != "draft" || st.Follow.Spent != 5 || len(st.Messages) == 0 || !strings.HasPrefix(st.Swarm.Runs[0].RunDir, v.Archive) {
				t.Fatal(st.Cleanup, st.Follow)
			}
			detail, err := runs.Load(ctx, v.Archive, r.TaskID)
			e.must(err)
			if detail.Candidates[0].Patch != "patch" {
				t.Fatal(detail)
			}
			if e.svc.Send(ctx, id, "another turn") == nil {
				t.Fatal("removed copy accepted a turn")
			}
			if _, err = e.svc.CleanupCopy(ctx, id, ""); err == nil {
				t.Fatal("second cleanup")
			}
		})
	}
}

func TestFinishCopyInterrupted(t *testing.T) {
	ctx := t.Context()
	e, _, id := carryEnv(t, "- [ ] 1\n", carryCheck(1, "1"), chtText("done"))
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	legacyCompletion(e, id)
	tr := wtTree(e, id)
	git := wtGit(e, e.root)
	git("merge", "--ff-only", tr.Branch)
	git("branch", "fibe/other")
	v, err := e.svc.CleanupCopy(ctx, id, "")
	e.must(err)
	if len(v.Delete) != 1 || len(v.Keep) != 1 {
		t.Fatal(v)
	}
	e.must(os.MkdirAll(v.Archive, 0700))
	oldToken := v.Token
	v.Token = ""
	e.must(e.store.SaveCleanup(ctx, v, nil))
	git("worktree", "unlock", tr.Path)
	git("worktree", "remove", tr.Path)
	e.restart()
	recovered := e.open(id).Cleanup
	if !recovered.Removed || recovered.Complete || len(recovered.Delete) != 1 || git("branch", "--list", tr.Branch) == "" {
		t.Fatal(recovered)
	}
	if _, err = e.svc.CleanupCopy(ctx, id, oldToken); err == nil {
		t.Fatal("stale token")
	}
	git("branch", "-f", tr.Branch, "HEAD^")
	next, err := e.svc.CleanupCopy(ctx, id, "")
	e.must(err)
	if len(next.Delete) > 0 || len(next.Keep) != 2 || !next.Removed {
		t.Fatal(next)
	}
	result, err := e.svc.CleanupCopy(ctx, id, next.Token)
	e.must(err)
	if !result.Complete || git("branch", "--list", tr.Branch) == "" {
		t.Fatal(result)
	}
}

// Старые записи done не содержат доказательств архивации.
func legacyCompletion(e *chtEnv, id string) {
	e.t.Helper()
	f := carryWait(e, id)
	if f.State != "paused" || f.Code != "finalization_blocked" || f.Closed != f.Total {
		e.t.Fatal(f)
	}
	f.State, f.Phase, f.Code, f.Reason = "done", "", "", ""
	e.must(e.store.SaveFollow(e.t.Context(), id, f))
	e.restart()
}
