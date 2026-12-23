package chat_test

import (
	"context"
	"database/sql"
	stdmaps "maps"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/skills"
)

func TestCarryRegressionLocalData(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			e, _, id := carryEnv(t, "- [ ] 1\n", carryCheck(1, "1"), chtText("done"))
			e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
			legacyCompletion(e, id)
			tr := wtTree(e, id)
			wtGit(e, e.root)("merge", "--ff-only", tr.Branch)
			plan, err := e.svc.CleanupCopy(t.Context(), id, "")
			e.must(err)
			git := wtGit(e, tr.Root)
			git("update-index", flag, "a.go")
			path := filepath.Join(tr.Root, "a.go")
			const draft = "draft data NOT committed\n"
			wtWrite(t, path, draft)
			index := git("ls-files", "-v", "a.go")
			for _, token := range []string{plan.Token, ""} {
				if result, err := e.svc.CleanupCopy(t.Context(), id, token); err == nil || !strings.Contains(err.Error(), "a.go") || result.Removed {
					t.Fatal(result, err)
				}
			}
			if _, err := e.svc.Worktree(t.Context(), id, "remove", tr.Root, nil); err == nil || !strings.Contains(err.Error(), "a.go") {
				t.Fatal(err)
			}
			if wtRead(t, path) != draft || git("ls-files", "-v", "a.go") != index || git("branch", "--list", tr.Branch) == "" {
				t.Fatal("unsafe removal changed data or index")
			}
		})
	}
}

func TestCarryRegressionResumeQueue(t *testing.T) {
	wait := make(chan struct{})
	defer close(wait)
	hold := chtText("abc")
	hold.hold = wait
	e, _, id := carryEnv(t, "- [ ] 1\n", hold, carryCheck(1, "1"), chtText("next"))
	e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
	e.wait(id, 1, "first", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta })
	e.send(id, "important user request")
	e.must(e.svc.Stop(t.Context(), id))
	e.must(e.svc.ControlFollow(t.Context(), id, "resume", 0))
	e.ended(id, 2)
	state := e.open(id)
	if len(state.Queue) != 0 || !strings.Contains(e.transcript(id), "important user request") || len(state.Turns) != 2 {
		t.Fatal(state.Queue, state.Turns)
	}
}

func TestCarryRegressionLostAssignment(t *testing.T) {
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("no progress"), chtText("no progress"))
	db, err := sql.Open("sqlite", e.db)
	e.must(err)
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER fail_assignment BEFORE INSERT ON messages WHEN NEW.turn=2 BEGIN SELECT RAISE(ABORT,'write failed'); END")
	e.must(err)
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, Status: run.StatusNeedsHuman, GateCmd: "true", GateTimeoutSec: 5, Error: "unique evidence abcxyz"}, nil
	})
	e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
	f := carryWait(e, id)
	if f.Recovery == nil {
		t.Fatal(f)
	}
	st := e.open(id)
	if f.Recovery.Delivered || st.Swarm.Runs[0].Noted || f.Recovery.Calls != 1 {
		t.Fatal(f, st.Swarm.Runs[0])
	}
	_, err = db.Exec("DROP TRIGGER fail_assignment")
	e.must(err)
	e.restart()
	e.must(e.svc.ControlFollow(t.Context(), id, "resume", 0))
	e.ended(id, 3)
	if strings.Count(e.transcript(id), "abcxyz") != 1 || !e.open(id).Swarm.Runs[0].Noted {
		t.Error("evidence missing even after restart and resume")
	}
}

func TestCarryRegressionReselectOld(t *testing.T) {
	ctx := t.Context()
	start := chtCalls(chtCall("s1", "start_swarm", swmCall))
	start2 := chtCalls(chtCall("s2", "start_swarm", swmCall))
	e, g, id := carryEnv(t, "- [ ] 1\n", start, chtText("waiting"), chtText("report1"), start2, chtText("waiting"), chtText("report2"))
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "judge failed", PaidCalls: 2}, nil
	})
	g.sel = func(_ context.Context, s run.SelectSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusReadyForReview, PaidCalls: 3}, nil
	}
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.ended(id, 2)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	e.ended(id, 4)
	before := e.open(id).Follow
	e.must(e.svc.ControlFollow(ctx, id, "limit", before.Spent))
	if err := e.svc.ReselectSwarm(ctx, id, 1); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatal(err)
	}
	e.must(e.svc.ControlFollow(ctx, id, "limit", 40))
	e.must(e.svc.ReselectSwarm(ctx, id, 1))
	e.wait(id, 1, "judge", func(ev chat.Event) bool { return ev.Run != nil && ev.Run.Status == string(run.StatusReadyForReview) })
	after := e.open(id)
	t.Logf("before=%v after=%v limit=%v latest=%v run1 paid=%d charges=%v", before.Spent, after.Follow.Spent, after.Follow.Limit, after.Follow.RunID, after.Swarm.Runs[0].PaidCalls, after.Follow.Charges)
	if after.Follow.Spent != before.Spent+1 || after.Follow.RunID != before.RunID || after.Follow.Charges[1] != 3 || after.Follow.Reserved != 0 {
		t.Error("unaccounted paid judge")
	}
}

func TestCarryRegressionDirtyDuringRecoveryPrep(t *testing.T) {
	ctx := t.Context()
	var change atomic.Bool
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtCalls(chtCall("fix", "write_file", `{"path":"accidental","content":"written"}`)), chtText("checked"), chtText("done"), chtText("done")))
	e, g, _ := wtEnv(t, st, func(o *chat.Options) {
		o.SkillRoots = func(root string) []skills.Root {
			if change.Swap(false) {
				if err := os.WriteFile(filepath.Join(root, "unrelated"), []byte("new user edit"), 0600); err != nil {
					t.Error(err)
				}
			}
			return nil
		}
	})
	wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
	wtWrite(t, e.path(carryFile), "- [ ] 1\n")
	swmGit(e)
	id := e.create()
	g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
		change.Store(true)
		return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, GateCmd: "true", GateTimeoutSec: 5, Status: run.StatusNeedsHuman, PaidCalls: 1}, nil
	})
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	f := carryWait(e, id)
	root := wtTree(e, id).Root
	_, foreign := os.Stat(filepath.Join(root, "unrelated"))
	_, written := os.Stat(filepath.Join(root, "accidental"))
	t.Logf("pause=%s recovery=%v foreign=%v written=%v", f.Code, f.Recovery, foreign, written)
	if foreign != nil || !os.IsNotExist(written) || f.Code != "recovery_blocked" || len(st.all()) != 2 {
		t.Error("paid recovery not blocked after foreign edit during model preparation")
	}
}

func TestCarryRegressionRecoveryProfile(t *testing.T) {
	for _, kind := range []string{"restart", "replace", "off", "missing_answer"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			main := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("reply from ordinary profile")))
			paid := chtNewStand(t, chtSteps(chtCalls(chtCall("q", "ask_user", `{"questions":[{"question":"Clarify?","kind":"text"}]}`)), chtText("reply from recovery")))
			other := chtNewStand(t, chtSteps(chtText("substitute"), chtText("substitute")))
			e, g, _ := wtEnv(t, main, nil)
			load := e.load
			var swapped atomic.Bool
			e.load = func(repo string) (*config.Config, error) {
				cfg, err := load(repo)
				p := cfg.Profiles["local"]
				p.Model = "approved"
				p.BaseURL = paid.url
				if swapped.Load() {
					p.BaseURL = other.url
					p.Model = "substitute"
				}
				if kind != "missing_answer" || !swapped.Load() {
					cfg.Profiles["repair"] = p
				}
				return cfg, err
			}
			e.restart()
			wtWrite(t, e.path("openspec/changes/demo/proposal.md"), "Update a.go")
			wtWrite(t, e.path(carryFile), "- [ ] 1\n")
			swmGit(e)
			id := e.create()
			g.set(func(_ context.Context, s run.DoSpec) (*run.RunReport, error) {
				if kind == "replace" {
					swapped.Store(true)
				}
				return &run.RunReport{TaskID: s.TaskID, BaseSHA: s.BaseRef, GateCmd: "true", GateTimeoutSec: 5, Status: run.StatusNeedsHuman, PaidCalls: 1}, nil
			})
			e.must(e.enableReviewed(ctx, id, "demo", 40, "repair", 0))
			if kind != "replace" {
				p := e.card(id, 1)
				if kind == "missing_answer" {
					swapped.Store(true)
					err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "go ahead"}})
					state := e.open(id)
					if err == nil || !strings.Contains(err.Error(), "repair") || state.Follow.Code != "recovery_blocked" || len(state.Pending) != 1 || len(main.all()) != 2 || len(paid.all()) != 1 || len(other.all()) != 0 {
						t.Fatalf("missing recovery model: err=%v state=%+v", err, state.Follow)
					}
					swapped.Store(false)
				} else if kind == "off" {
					e.must(e.svc.ControlFollow(ctx, id, "off", 0))
				}
				e.restart()
				t.Logf("state after restart=%s", e.open(id).Follow.Code)
				e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "go ahead"}}))
				e.ended(id, 2)
			} else {
				carryWait(e, id)
			}
			t.Logf("requests ordinary=%d approved=%d substitute=%d", len(main.all()), len(paid.all()), len(other.all()))
			if len(main.all()) != 2 || len(other.all()) != 0 || kind != "replace" && len(paid.all()) != 2 || kind == "replace" && (len(paid.all()) != 0 || e.open(id).Follow.Code != "recovery_blocked") {
				t.Error("wrong recovery provider")
			}
		})
	}
}

func TestCarryRegressionDuplicateRejection(t *testing.T) {
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s", "start_swarm", stlCall)), chtText("ack"), chtText("wait"), chtText("wait")))
	files := stdmaps.Clone(stlMaven)
	files["openspec/changes/demo/proposal.md"] = "Update pom.xml"
	files[carryFile] = "- [ ] 1\n"
	root := t.TempDir()
	e, _, _, _ := stlNew(t, st, files, true, func(o *chat.Options) { o.WorktreeRoot = root; reviewOptions(o, &specStub{}) })
	id := e.create()
	e.must(e.enableReviewed(t.Context(), id, "demo", 40, "", 0))
	e.card(id, 1)
	e.must(e.svc.RejectSwarm(t.Context(), id, 1, "unique refusal A17"))
	e.ended(id, 2)
	n := strings.Count(e.transcript(id), "unique refusal A17")
	t.Logf("refusal copies=%d", n)
	if n != 1 {
		t.Error("duplicate refusal")
	}
}

func TestCarryRegressionLostNote(t *testing.T) {
	ctx := t.Context()
	signal, finish := make(chan struct{}), make(chan struct{})
	e, g, id := carryEnv(t, "- [ ] 1\n", chtCalls(chtCall("s", "start_swarm", swmCall)), chtText("waiting"), chtText("continue"), chtText("wait"))
	db, err := sql.Open("sqlite", e.db)
	e.must(err)
	defer db.Close()
	_, err = db.Exec("CREATE TRIGGER fail_note BEFORE INSERT ON messages WHEN NEW.turn=2 BEGIN SELECT RAISE(ABORT,'write failed'); END")
	e.must(err)
	g.set(func(c context.Context, s run.DoSpec) (*run.RunReport, error) {
		select {
		case <-signal:
		case <-c.Done():
			return nil, c.Err()
		}
		s.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageRepair})
		select {
		case <-finish:
		case <-c.Done():
			return nil, c.Err()
		}
		return swmReady(c, s)
	})
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.ended(id, 1)
	swmWaitRun(e, id, 1, history.RunRunning)
	close(signal)
	e.ended(id, 2)
	_, err = db.Exec("DROP TRIGGER fail_note")
	e.must(err)
	close(finish)
	swmWaitRun(e, id, 1, history.RunFinished)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	e.ended(id, 3)
	if !strings.Contains(e.transcript(id), "moved to the repair step") {
		t.Error("progress note lost before message saved")
	}
}

// Включение с готовым победителем не списывает историю роя повторно.
func TestCarrySelectedWinner(t *testing.T) {
	ctx := t.Context()
	e, g, id := carryEnv(t, "- [ ] 1\n",
		chtCalls(chtCall("again", "start_swarm", swmCall)),
		chtCalls(chtCall("apply", "apply_swarm", `{"run_id":1}`)),
		chtCalls(chtCall("repeat", "apply_swarm", `{"run_id":1}`)),
		carryCheck(1, "1", "solution"), chtText("done"))
	g.set(func(ctx context.Context, s run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(s.RepoRoot, s.BaseRef, s.TaskID, map[string][]byte{"solution": []byte("selected")}); err != nil {
			return nil, err
		}
		return swmReady(ctx, s)
	})
	r := swmPropose(e, id, "existing winner")
	if err := e.enableReviewed(ctx, id, "demo", 40, "", r.ID); err == nil || !strings.Contains(err.Error(), "run 1") {
		t.Fatal(err)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunFinished)
	o, err := e.svc.FollowOptions(ctx, id)
	e.must(err)
	if len(o.Ready) != 1 || o.Ready[0] != r.ID {
		t.Fatal(o)
	}
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", r.ID))
	f := carryWait(e, id)
	if f.State != "paused" || f.Code != "finalization_blocked" || f.Spent != 1 || len(g.calls()) != 1 || !swmRuns(e, id)[0].Applied {
		t.Fatal(f, e.transcript(id))
	}
	chtContains(t, "selected winner", e.transcript(id), "finish or apply swarm run 1 first", "already applied")
}

// Судья предыдущего прогона не может потратить запас текущего.
func TestCarryConcurrentReservations(t *testing.T) {
	ctx := t.Context()
	e, g, id := carryEnv(t, "- [ ] 1\n",
		chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("waiting"), chtText("reported"),
		chtCalls(chtCall("s2", "start_swarm", swmCall)), chtText("waiting"))
	release := make(chan struct{})
	g.set(func(c context.Context, s run.DoSpec) (*run.RunReport, error) {
		if len(g.calls()) == 1 {
			return &run.RunReport{TaskID: s.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "judge unavailable", PaidCalls: 2}, nil
		}
		return swmGate(release, swmReady)(c, s)
	})
	g.sel = func(c context.Context, s run.SelectSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: s.TaskID, Status: run.StatusReadyForReview, PaidCalls: 3}, nil
	}
	e.must(e.enableReviewed(ctx, id, "demo", 40, "", 0))
	e.ended(id, 2)
	e.must(e.svc.ControlFollow(ctx, id, "resume", 0))
	swmWaitRun(e, id, 2, history.RunRunning)
	e.ended(id, 3)
	f := e.open(id).Follow
	if f.Reserved <= 0 || f.Reservations[2] != f.Reserved {
		t.Fatal(f)
	}
	e.must(e.svc.ControlFollow(ctx, id, "limit", f.Spent+f.Reserved))
	if err := e.svc.ReselectSwarm(ctx, id, 1); err == nil {
		t.Fatal("spent current run reservation")
	}
	e.must(e.svc.ControlFollow(ctx, id, "limit", 40))
	e.must(e.svc.ReselectSwarm(ctx, id, 1))
	both := e.open(id).Follow
	if both.Reservations[2] != f.Reserved || both.Reservations[1] <= 0 || both.Reserved != both.Reservations[1]+f.Reserved {
		t.Fatal(both)
	}
	e.must(e.svc.ControlFollow(ctx, id, "pause", 0))
	close(release)
	e.wait(id, 1, "old run completed", func(ev chat.Event) bool {
		return ev.Run != nil && ev.Run.ID == 1 && ev.Run.Status == string(run.StatusReadyForReview)
	})
	done := e.open(id).Follow
	if done.RunID != 2 || done.Reserved != 0 || done.Spent != f.Spent+4 || done.Charges[1] != 3 || done.Charges[2] != 3 {
		t.Fatal(done)
	}
}
