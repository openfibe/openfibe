package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

var ssNow = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

const ssDay = 24 * time.Hour

// ssGit — заглушка Git: учитывает вызовы по путям.
type ssGit struct {
	top      string
	wts      []gitx.WorktreeEntry
	commit   map[string]time.Time
	reg      map[string]time.Time
	headCall map[string]int
	regCall  map[string]int
	comCall  map[string]int
}

func newSSGit(top string, wts ...gitx.WorktreeEntry) *ssGit {
	return &ssGit{top: top, wts: wts, commit: map[string]time.Time{}, reg: map[string]time.Time{},
		headCall: map[string]int{}, regCall: map[string]int{}, comCall: map[string]int{}}
}

func (g *ssGit) Inside(context.Context, string) (bool, bool, string, error) {
	return true, false, g.top, nil
}
func (g *ssGit) HeadState(_ context.Context, dir string) (gitx.HeadState, error) {
	g.headCall[dir]++
	return gitx.HeadState{Branch: "main", ShortSHA: "abc"}, nil
}
func (g *ssGit) LocalBranches(context.Context, string) ([]gitx.LocalBranch, error) {
	return []gitx.LocalBranch{{Name: "main", SHA: "h0"}}, nil
}
func (g *ssGit) Worktrees(context.Context, string) ([]gitx.WorktreeEntry, error) { return g.wts, nil }
func (g *ssGit) RegisteredAt(_ context.Context, dir string) (time.Time, bool, error) {
	g.regCall[dir]++
	t, ok := g.reg[dir]
	return t, ok, nil
}
func (g *ssGit) CommitTime(_ context.Context, dir, _ string) (time.Time, error) {
	g.comCall[dir]++
	return g.commit[dir], nil
}

type ssSessions struct{ list []Session }

func (s ssSessions) ListSessions(context.Context) ([]Session, error) { return s.list, nil }

type ssRuns struct{ list []Run }

func (r ssRuns) ListRuns(context.Context) ([]Run, error) { return r.list, nil }

type ssTurns struct{}

func (ssTurns) ActiveSessions() []string { return nil }

// ssInsp — заглушка Inspector.
type ssInsp struct {
	base      gitx.BaseBranch
	baseOK    bool
	baseErr   error
	baseCalls int
	merged    map[string]bool
	mergedErr error
	regID     map[string]string
	regAt     map[string]time.Time
}

func (i *ssInsp) DetectBase(context.Context, string) (gitx.BaseBranch, bool, error) {
	i.baseCalls++
	return i.base, i.baseOK, i.baseErr
}
func (i *ssInsp) IsMerged(_ context.Context, dir, _, _ string) (bool, error) {
	return i.merged[dir], i.mergedErr
}
func (i *ssInsp) Registration(_ context.Context, _, wt string) (string, time.Time, bool, error) {
	id, ok := i.regID[wt]
	return id, i.regAt[wt], ok, nil
}

func mainEntry() gitx.WorktreeEntry {
	return gitx.WorktreeEntry{Path: "/r", HEAD: "h0", Branch: "main", Main: true}
}

func mainBase() gitx.BaseBranch {
	return gitx.BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}
}

func ssOverview(t *testing.T, g *ssGit, sess []Session, runs []Run, insp Inspector) Overview {
	t.Helper()
	svc := New(g, ssSessions{sess}, ssRuns{runs}, ssTurns{}, func() time.Time { return ssNow })
	if insp != nil {
		if svc.WithInspector(insp) != svc {
			t.Fatal("WithInspector must return the service")
		}
	}
	ov, err := svc.Overview(context.Background(), "/r")
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

func findWT(t *testing.T, list []Worktree, path string) Worktree {
	t.Helper()
	for _, w := range list {
		if w.Path == path {
			return w
		}
	}
	t.Fatalf("worktree %s not found in %+v", path, list)
	return Worktree{}
}

func TestStaleMerged(t *testing.T) {
	for _, detached := range []bool{false, true} {
		e := gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"}
		if detached {
			e = gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Detached: true}
		}
		g := newSSGit("/r", mainEntry(), e)
		g.commit["/r-wt"] = ssNow.Add(-3 * ssDay)
		insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{"/r-wt": true}}
		ov := ssOverview(t, g, nil, nil, insp)
		w := findWT(t, ov.Worktrees, "/r-wt")
		if w.Stale == nil || w.Stale.Kind != StaleMerged || w.Stale.Base != "main" {
			t.Fatalf("detached=%v: stale = %+v", detached, w.Stale)
		}
		if ov.Base != "main" {
			t.Fatalf("Base = %q", ov.Base)
		}
		if insp.baseCalls != 1 {
			t.Fatalf("DetectBase calls = %d", insp.baseCalls)
		}
		if m := findWT(t, ov.Worktrees, "/r"); m.Stale != nil {
			t.Fatalf("main stale = %+v", m.Stale)
		}
	}
}

func TestStaleOriginBaseLocalMain(t *testing.T) {
	base := gitx.BaseBranch{Ref: "refs/remotes/origin/main", Name: "origin/main", Short: "main"}
	for _, tc := range []struct {
		age  time.Duration
		want *Stale
	}{
		{3 * ssDay, nil},
		{20 * ssDay, &Stale{Kind: StaleNoActivity, Days: 20}},
	} {
		g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "main"})
		g.commit["/r-wt"] = ssNow.Add(-tc.age)
		insp := &ssInsp{base: base, baseOK: true, merged: map[string]bool{"/r-wt": true}}
		ov := ssOverview(t, g, nil, nil, insp)
		if ov.Base != "origin/main" {
			t.Fatalf("Base = %q", ov.Base)
		}
		got := findWT(t, ov.Worktrees, "/r-wt").Stale
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Fatalf("age %v: stale = %+v, want %+v", tc.age, got, tc.want)
		}
	}
}

func TestStaleFreshWorktreeNotMerged(t *testing.T) {
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"})
	g.commit["/r-wt"] = ssNow.Add(-7 * ssDay)
	g.reg["/r-wt"] = ssNow.Add(-time.Hour)
	insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{"/r-wt": true}}
	w := findWT(t, ssOverview(t, g, nil, nil, insp).Worktrees, "/r-wt")
	if w.Stale != nil {
		t.Fatalf("stale = %+v", w.Stale)
	}
	if !w.Activity.Equal(ssNow.Add(-time.Hour)) {
		t.Fatalf("activity = %v", w.Activity)
	}
}

func TestStaleNoActivityNotMerged(t *testing.T) {
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"})
	g.commit["/r-wt"] = ssNow.Add(-20 * ssDay)
	insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{}}
	for _, i := range []Inspector{insp, nil} {
		ov := ssOverview(t, g, nil, nil, i)
		got := findWT(t, ov.Worktrees, "/r-wt").Stale
		if got == nil || *got != (Stale{Kind: StaleNoActivity, Days: 20}) {
			t.Fatalf("stale = %+v", got)
		}
	}
}

func TestStaleInspectorErrorSkipsMerged(t *testing.T) {
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"})
	g.commit["/r-wt"] = ssNow.Add(-3 * ssDay)
	insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{"/r-wt": true}, mergedErr: errors.New("boom")}
	ov := ssOverview(t, g, nil, nil, insp)
	if s := findWT(t, ov.Worktrees, "/r-wt").Stale; s != nil {
		t.Fatalf("stale = %+v", s)
	}
}

func TestStaleBusyWorkingNotStale(t *testing.T) {
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"})
	g.commit["/r-wt"] = ssNow.Add(-2 * ssDay)
	sess := []Session{{ID: "W", Repo: "/r-wt", UpdatedAt: ssNow.Add(-2 * ssDay)}}
	runs := []Run{{ID: 3, SessionID: "W", TaskID: "x", State: "running"}}
	insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{"/r-wt": true}}
	w := findWT(t, ssOverview(t, g, sess, runs, insp).Worktrees, "/r-wt")
	if w.Busy.Kind != BusyWorking || w.Stale != nil {
		t.Fatalf("busy=%+v stale=%+v", w.Busy, w.Stale)
	}
}

func TestStaleMissingSkipsGit(t *testing.T) {
	p := "/r/.fibe/wt/t-1-c1"
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: p, HEAD: "h1", Branch: "f", Prunable: true})
	g.reg[p] = ssNow
	at := ssNow.Add(-5 * ssDay)
	insp := &ssInsp{base: mainBase(), baseOK: true,
		regID: map[string]string{p: "x1"}, regAt: map[string]time.Time{p: at}}
	sess := []Session{{ID: "S", Repo: "/r"}}
	runs := []Run{{ID: 7, SessionID: "S", TaskID: "t-1", State: "finished"}}
	ov := ssOverview(t, g, sess, runs, insp)
	w := findWT(t, ov.Swarm, p)
	if w.Stale == nil || w.Stale.Kind != StaleMissing {
		t.Fatalf("stale = %+v", w.Stale)
	}
	if g.headCall[p]+g.regCall[p]+g.comCall[p] != 0 {
		t.Fatalf("git called for missing: %v %v %v", g.headCall[p], g.regCall[p], g.comCall[p])
	}
	if w.ID != "x1" || !w.Activity.Equal(at) {
		t.Fatalf("ID=%q activity=%v", w.ID, w.Activity)
	}
}

func swarmFixture(path string) (*ssGit, []Session) {
	g := newSSGit("/r", mainEntry(), gitx.WorktreeEntry{Path: path, HEAD: "h1", Branch: "b"})
	g.commit[path] = ssNow.Add(-time.Hour)
	return g, []Session{{ID: "S", Repo: "/r"}}
}

func TestSwarmLinkedFailed(t *testing.T) {
	p := "/r/.fibe/wt/t-1-c1"
	g, sess := swarmFixture(p)
	runs := []Run{{ID: 7, SessionID: "S", TaskID: "t-1", State: "failed"}}
	ov := ssOverview(t, g, sess, runs, nil)
	for _, w := range ov.Worktrees {
		if w.Path == p {
			t.Fatal("swarm worktree must not be in Worktrees")
		}
	}
	w := findWT(t, ov.Swarm, p)
	if w.Swarm == nil || !w.Swarm.Linked || w.Swarm.RunID != 7 || w.Swarm.Protected || w.Swarm.State != "failed" {
		t.Fatalf("swarm = %+v", w.Swarm)
	}
	if w.Stale == nil || *w.Stale != (Stale{Kind: StaleSwarmRunNotActive, RunID: 7}) {
		t.Fatalf("stale = %+v", w.Stale)
	}
}

func TestSwarmLinkedRunning(t *testing.T) {
	p := "/r/.fibe/wt/t-1-c1"
	g, sess := swarmFixture(p)
	runs := []Run{{ID: 7, SessionID: "S", TaskID: "t-1", State: "running"}}
	w := findWT(t, ssOverview(t, g, sess, runs, nil).Swarm, p)
	if w.Busy != (Busy{Kind: BusyWorking, By: "run", RunID: 7}) || w.Stale != nil || !w.Swarm.Protected {
		t.Fatalf("busy=%+v stale=%+v swarm=%+v", w.Busy, w.Stale, w.Swarm)
	}
}

func TestSwarmTryProposedRejected(t *testing.T) {
	p := "/r/.fibe/wt/t-try-20261219-101010-r9-x"
	for _, st := range []string{"proposed", "rejected"} {
		g, sess := swarmFixture(p)
		runs := []Run{{ID: 9, SessionID: "S", TaskID: "other", State: st}}
		w := findWT(t, ssOverview(t, g, sess, runs, nil).Swarm, p)
		if !w.Swarm.Linked || !w.Swarm.Try || !w.Swarm.Protected || w.Swarm.RunID != 9 || w.Stale != nil {
			t.Fatalf("%s: swarm=%+v stale=%+v", st, w.Swarm, w.Stale)
		}
	}
}

func TestSwarmNoRecordMerged(t *testing.T) {
	p := "/r/.fibe/wt/t-1-c1"
	g, sess := swarmFixture(p)
	g.commit[p] = ssNow.Add(-20 * ssDay)
	insp := &ssInsp{base: mainBase(), baseOK: true, merged: map[string]bool{p: true}}
	w := findWT(t, ssOverview(t, g, sess, nil, insp).Swarm, p)
	if w.Swarm.Linked || w.Swarm.Reason != "no_record" || !w.Swarm.Protected {
		t.Fatalf("swarm = %+v", w.Swarm)
	}
	if w.Stale == nil || w.Stale.Kind != StaleMerged {
		t.Fatalf("stale = %+v", w.Stale)
	}
}

func TestSwarmAmbiguous(t *testing.T) {
	p := "/r/.fibe/wt/t-1-c-c1"
	g, sess := swarmFixture(p)
	runs := []Run{
		{ID: 1, SessionID: "S", TaskID: "t-1", State: "finished"},
		{ID: 2, SessionID: "S", TaskID: "t-1-c", State: "finished"},
	}
	w := findWT(t, ssOverview(t, g, sess, runs, nil).Swarm, p)
	if w.Swarm.Linked || w.Swarm.Reason != "ambiguous" || !w.Swarm.Protected {
		t.Fatalf("swarm = %+v", w.Swarm)
	}
}

func TestSwarmUnderLinkedWorktree(t *testing.T) {
	p := "/r-wt/.fibe/wt/t-2-a"
	g := newSSGit("/r", mainEntry(),
		gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"},
		gitx.WorktreeEntry{Path: p, HEAD: "h2", Branch: "g"})
	g.commit[p] = ssNow.Add(-time.Hour)
	sess := []Session{{ID: "S", Repo: "/r-wt"}}
	runs := []Run{{ID: 4, SessionID: "S", TaskID: "t-2", State: "finished"}}
	w := findWT(t, ssOverview(t, g, sess, runs, nil).Swarm, p)
	if !w.Swarm.Linked || w.Swarm.RunID != 4 {
		t.Fatalf("swarm = %+v", w.Swarm)
	}
}
