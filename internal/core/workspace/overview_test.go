package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// fakeGit — заглушка Git с настраиваемым поведением; пути-строки на диске не
// существуют, нормализация падает на Clean.
type fakeGit struct {
	inside    bool
	bare      bool
	top       string
	insideErr error
	heads     map[string]gitx.HeadState
	headErrs  map[string]error
	branches  []gitx.LocalBranch
	branchErr error
	wts       []gitx.WorktreeEntry
	wtErr     error
	commit    func(dir, rev string) (time.Time, error)
	reg       func(dir string) (time.Time, bool, error)
}

func (f *fakeGit) Inside(ctx context.Context, dir string) (bool, bool, string, error) {
	return f.inside, f.bare, f.top, f.insideErr
}

func (f *fakeGit) HeadState(ctx context.Context, dir string) (gitx.HeadState, error) {
	if err, ok := f.headErrs[dir]; ok {
		return gitx.HeadState{}, err
	}
	return f.heads[dir], nil
}

func (f *fakeGit) LocalBranches(ctx context.Context, dir string) ([]gitx.LocalBranch, error) {
	return f.branches, f.branchErr
}

func (f *fakeGit) Worktrees(ctx context.Context, dir string) ([]gitx.WorktreeEntry, error) {
	return f.wts, f.wtErr
}

func (f *fakeGit) RegisteredAt(ctx context.Context, dir string) (time.Time, bool, error) {
	if f.reg != nil {
		return f.reg(dir)
	}
	return time.Time{}, false, nil
}

func (f *fakeGit) CommitTime(ctx context.Context, dir, rev string) (time.Time, error) {
	if f.commit != nil {
		return f.commit(dir, rev)
	}
	return time.Time{}, nil
}

// fakeSessions — заглушка Sessions со счётчиком вызовов.
type fakeSessions struct {
	list  []Session
	err   error
	calls int
}

func (f *fakeSessions) ListSessions(ctx context.Context) ([]Session, error) {
	f.calls++
	return f.list, f.err
}

// fakeRuns — заглушка Runs.
type fakeRuns struct {
	list []Run
	err  error
}

func (f *fakeRuns) ListRuns(ctx context.Context) ([]Run, error) {
	return f.list, f.err
}

// fakeTurns — заглушка ActiveTurns.
type fakeTurns struct {
	active []string
}

func (f fakeTurns) ActiveSessions() []string { return f.active }

// okGit — заглушка Git для доступного репозитория с корнем top.
func okGit(top string) *fakeGit {
	return &fakeGit{
		inside: true,
		top:    top,
		heads:  map[string]gitx.HeadState{top: {Branch: "main", ShortSHA: "abc1234"}},
	}
}

// gitFailure — типизированный сбой git для тестов отказов.
func gitFailure() *gitx.GitError {
	return &gitx.GitError{Op: "list", Stderr: "fatal: x", Err: errors.New("exit 128")}
}

// Доступность: вне git, голый репозиторий, нерождённый HEAD.
func TestOverviewAvailability(t *testing.T) {
	ctx := context.Background()

	t.Run("outside_git", func(t *testing.T) {
		svc := New(&fakeGit{}, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
		ov, err := svc.Overview(ctx, "/repo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ov.Availability != "outside_git" {
			t.Errorf("availability = %q, want outside_git", ov.Availability)
		}
		if len(ov.Worktrees) != 0 || len(ov.Branches) != 0 {
			t.Errorf("outside_git must carry no worktrees/branches, got %+v", ov)
		}
	})

	t.Run("bare", func(t *testing.T) {
		g := okGit("/repo")
		g.bare = true
		svc := New(g, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
		ov, err := svc.Overview(ctx, "/repo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ov.Availability != "unsupported_bare" {
			t.Errorf("availability = %q, want unsupported_bare", ov.Availability)
		}
	})

	t.Run("unborn", func(t *testing.T) {
		g := okGit("/repo")
		g.heads["/repo"] = gitx.HeadState{Unborn: true, Branch: "main"}
		svc := New(g, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
		ov, err := svc.Overview(ctx, "/repo")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ov.Availability != "unborn" {
			t.Errorf("availability = %q, want unborn", ov.Availability)
		}
		if !ov.Head.Unborn || ov.Head.Branch != "main" {
			t.Errorf("head = %+v, want unborn head of branch main", ov.Head)
		}
		if len(ov.Worktrees) != 0 || len(ov.Branches) != 0 {
			t.Errorf("unborn must carry no worktrees/branches, got %+v", ov)
		}
	})
}

// Отказ git на HeadState, LocalBranches или Worktrees — *Refusal с kind
// git_failed и текстом stderr.
func TestOverviewGitFailed(t *testing.T) {
	ctx := context.Background()
	failure := gitFailure()

	cases := []struct {
		name string
		git  *fakeGit
	}{
		{
			name: "head_state",
			git: func() *fakeGit {
				g := okGit("/repo")
				g.headErrs = map[string]error{"/repo": failure}
				return g
			}(),
		},
		{
			name: "local_branches",
			git: func() *fakeGit {
				g := okGit("/repo")
				g.branchErr = failure
				return g
			}(),
		},
		{
			name: "worktrees",
			git: func() *fakeGit {
				g := okGit("/repo")
				g.wtErr = failure
				return g
			}(),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(tc.git, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
			_, err := svc.Overview(ctx, "/repo")
			if err == nil {
				t.Fatal("expected an error, got nil")
			}
			var ref *Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("error %v is not a *Refusal", err)
			}
			if ref.Kind != "git_failed" {
				t.Errorf("kind = %q, want git_failed", ref.Kind)
			}
			if ref.GitStderr != "fatal: x" {
				t.Errorf("git stderr = %q, want %q", ref.GitStderr, "fatal: x")
			}
			if !errors.Is(err, failure.Err) {
				t.Errorf("error must unwrap to the git cause, got %v", err)
			}
		})
	}
}

// Сбой HeadState одного ворктри не топит обзор: только ChangesKnown=false.
func TestOverviewHeadStatePerWorktree(t *testing.T) {
	ctx := context.Background()
	g := okGit("/repo")
	g.heads["/repo"] = gitx.HeadState{Branch: "main", Changes: 3, Tracked: 1}
	g.heads["/repo-wt"] = gitx.HeadState{Branch: "w", Changes: 5, Tracked: 2}
	g.headErrs = map[string]error{"/repo-wt": errors.New("boom")}
	g.wts = []gitx.WorktreeEntry{
		{Path: "/repo", HEAD: "aaa", Branch: "main", Main: true},
		{Path: "/repo-wt", HEAD: "bbb", Branch: "w"},
	}
	svc := New(g, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
	ov, err := svc.Overview(ctx, "/repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ov.Availability != "available" {
		t.Errorf("availability = %q, want available", ov.Availability)
	}
	for _, wt := range ov.Worktrees {
		switch wt.Path {
		case "/repo":
			if !wt.ChangesKnown || wt.Changes != 3 || wt.Tracked != 1 {
				t.Errorf("/repo: ChangesKnown=%v Changes=%d Tracked=%d, want true 3 1",
					wt.ChangesKnown, wt.Changes, wt.Tracked)
			}
		case "/repo-wt":
			if wt.ChangesKnown {
				t.Errorf("/repo-wt: ChangesKnown must be false after a head failure, got %+v", wt)
			}
		default:
			t.Errorf("unexpected worktree %q", wt.Path)
		}
	}
}

// Привязка сессий по нормализованному Repo и Activity: последние из
// UpdatedAt сессий, CommitTime и RegisteredAt; подкаталог не принадлежит.
func TestOverviewSessionsAndActivity(t *testing.T) {
	ctx := context.Background()
	t1 := time.Unix(200, 0)
	t2 := time.Unix(300, 0)
	t3 := time.Unix(400, 0)
	old := time.Unix(100, 0)

	g := okGit("/repo")
	g.wts = []gitx.WorktreeEntry{
		{Path: "/repo", HEAD: "aaa", Branch: "main", Main: true},
		{Path: "/repo-wt", HEAD: "bbb", Branch: "w"},
	}
	g.commit = func(dir, rev string) (time.Time, error) { return old, nil }
	g.reg = func(dir string) (time.Time, bool, error) { return old, true, nil }
	sessions := &fakeSessions{list: []Session{
		{ID: "s1", Repo: "/repo-wt", UpdatedAt: t1},
		{ID: "s2", Repo: "/repo-wt/", UpdatedAt: t2},    // завершающий слэш: тот же путь
		{ID: "s3", Repo: "/repo-wt/sub", UpdatedAt: t3}, // подкаталог: не принадлежит
	}}
	svc := New(g, sessions, &fakeRuns{}, fakeTurns{}, time.Now)
	ov, err := svc.Overview(ctx, "/repo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if sessions.calls != 1 {
		t.Errorf("ListSessions called %d times, want 1", sessions.calls)
	}
	for _, wt := range ov.Worktrees {
		if wt.Path != "/repo-wt" {
			continue
		}
		if len(wt.Sessions) != 2 || wt.Sessions[0] != "s1" || wt.Sessions[1] != "s2" {
			t.Errorf("sessions = %v, want [s1 s2]", wt.Sessions)
		}
		if !wt.Activity.Equal(t2) {
			t.Errorf("activity = %v, want %v", wt.Activity, t2)
		}
		if wt.Busy.Kind != "open" {
			t.Errorf("busy = %+v, want open with sessions", wt.Busy)
		}
	}
}

// Занятость: активный ход, состояния прогонов, отсутствие сессий.
func TestOverviewBusy(t *testing.T) {
	ctx := context.Background()
	newSvc := func(g *fakeGit, ss *fakeSessions, rr *fakeRuns, tt fakeTurns) *Service {
		return New(g, ss, rr, tt, time.Now)
	}
	gitFor := func() *fakeGit {
		g := okGit("/repo-wt")
		g.wts = []gitx.WorktreeEntry{{Path: "/repo-wt", HEAD: "bbb", Branch: "w", Main: true}}
		return g
	}
	sessionsFor := func() *fakeSessions {
		return &fakeSessions{list: []Session{{ID: "s1", Repo: "/repo-wt"}}}
	}
	busyOf := func(t *testing.T, ov Overview) Busy {
		t.Helper()
		if len(ov.Worktrees) != 1 {
			t.Fatalf("want exactly one worktree, got %+v", ov.Worktrees)
		}
		return ov.Worktrees[0].Busy
	}

	workingStates := []string{"queued", "trying", "running"}
	for _, st := range workingStates {
		t.Run("working/"+st, func(t *testing.T) {
			svc := newSvc(gitFor(), sessionsFor(), &fakeRuns{list: []Run{
				{ID: 42, SessionID: "s1", State: st},
			}}, fakeTurns{})
			ov, err := svc.Overview(ctx, "/repo-wt")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			b := busyOf(t, ov)
			if b.Kind != "working" || b.By != "run" || b.RunID != 42 {
				t.Errorf("busy = %+v, want working/run/42", b)
			}
		})
	}

	idleStates := []string{"proposed", "finished", "failed", "interrupted", "rejected"}
	for _, st := range idleStates {
		t.Run("open/"+st, func(t *testing.T) {
			svc := newSvc(gitFor(), sessionsFor(), &fakeRuns{list: []Run{
				{ID: 42, SessionID: "s1", State: st},
			}}, fakeTurns{})
			ov, err := svc.Overview(ctx, "/repo-wt")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if b := busyOf(t, ov); b.Kind != "open" || b.By != "" || b.RunID != 0 {
				t.Errorf("busy = %+v, want open for state %q", b, st)
			}
		})
	}

	t.Run("lowest_id_wins", func(t *testing.T) {
		svc := newSvc(gitFor(), sessionsFor(), &fakeRuns{list: []Run{
			{ID: 7, SessionID: "s1", State: "running"},
			{ID: 3, SessionID: "s1", State: "queued"},
			{ID: 1, SessionID: "s1", State: "running"},
			{ID: 0, SessionID: "other", State: "running"}, // чужая сессия
		}}, fakeTurns{})
		ov, err := svc.Overview(ctx, "/repo-wt")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b := busyOf(t, ov); b.Kind != "working" || b.By != "run" || b.RunID != 1 {
			t.Errorf("busy = %+v, want working/run/1 (lowest id of own sessions)", b)
		}
	})

	t.Run("free_without_sessions", func(t *testing.T) {
		svc := newSvc(gitFor(), &fakeSessions{}, &fakeRuns{}, fakeTurns{})
		ov, err := svc.Overview(ctx, "/repo-wt")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b := busyOf(t, ov); b.Kind != "free" {
			t.Errorf("busy = %+v, want free", b)
		}
	})

	t.Run("turn_beats_all", func(t *testing.T) {
		svc := newSvc(gitFor(), sessionsFor(), &fakeRuns{list: []Run{
			{ID: 5, SessionID: "s1", State: "running"},
		}}, fakeTurns{active: []string{"s1"}})
		ov, err := svc.Overview(ctx, "/repo-wt")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if b := busyOf(t, ov); b.Kind != "working" || b.By != "turn" {
			t.Errorf("busy = %+v, want working/turn", b)
		}
	})
}

// Порядок ворктри (текущая, затем основная, затем по пути) и ветки:
// Current и WorktreePath чужой ворктри.
func TestOverviewOrderingAndBranches(t *testing.T) {
	ctx := context.Background()
	g := okGit("/repo-wt")
	g.heads["/repo"] = gitx.HeadState{Branch: "main"}
	g.heads["/repo-wt"] = gitx.HeadState{Branch: "w"}
	g.heads["/repo-x"] = gitx.HeadState{Branch: "x"}
	g.wts = []gitx.WorktreeEntry{
		{Path: "/repo", HEAD: "aaa", Branch: "main", Main: true},
		{Path: "/repo-wt", HEAD: "bbb", Branch: "w"},
		{Path: "/repo-x", HEAD: "ccc", Branch: "x"},
	}
	g.branches = []gitx.LocalBranch{
		{Name: "x", SHA: "ccc"},
		{Name: "main", SHA: "aaa"},
		{Name: "alpha", SHA: "zzz"},
		{Name: "w", SHA: "bbb"},
	}
	svc := New(g, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
	ov, err := svc.Overview(ctx, "/repo-wt")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(ov.Worktrees) != 3 {
		t.Fatalf("want 3 worktrees, got %+v", ov.Worktrees)
	}
	if ov.Worktrees[0].Path != "/repo-wt" || !ov.Worktrees[0].Current {
		t.Errorf("worktrees[0] = %+v, want current /repo-wt", ov.Worktrees[0])
	}
	if ov.Worktrees[1].Path != "/repo" || !ov.Worktrees[1].Main || ov.Worktrees[1].Current {
		t.Errorf("worktrees[1] = %+v, want main /repo", ov.Worktrees[1])
	}
	if ov.Worktrees[2].Path != "/repo-x" {
		t.Errorf("worktrees[2] = %+v, want /repo-x", ov.Worktrees[2])
	}
	if ov.Root != "/repo-wt" {
		t.Errorf("root = %q, want /repo-wt", ov.Root)
	}
	if len(ov.Branches) != 4 {
		t.Fatalf("want 4 branches, got %+v", ov.Branches)
	}
	for i, want := range []string{"alpha", "main", "w", "x"} {
		if ov.Branches[i].Name != want {
			t.Errorf("branches[%d] = %q, want %q", i, ov.Branches[i].Name, want)
		}
	}
	bmain := ov.Branches[1]
	if bmain.Current || bmain.WorktreePath != "/repo" || bmain.WorktreeMissing {
		t.Errorf("branch main = %+v, want current=false worktree /repo", bmain)
	}
	bw := ov.Branches[2]
	if !bw.Current || bw.WorktreePath != "" {
		t.Errorf("branch w = %+v, want current with no other worktree", bw)
	}
	balpha := ov.Branches[0]
	if balpha.Current || balpha.WorktreePath != "" {
		t.Errorf("branch alpha = %+v, want no worktree", balpha)
	}
}

// Ошибки ListSessions и ListRuns возвращаются обёрнутыми.
func TestOverviewListErrorsWrapped(t *testing.T) {
	ctx := context.Background()
	sentinel := errors.New("nope")
	g := okGit("/repo")
	g.wts = []gitx.WorktreeEntry{{Path: "/repo", HEAD: "aaa", Branch: "main", Main: true}}

	svc := New(g, &fakeSessions{err: sentinel}, &fakeRuns{}, fakeTurns{}, time.Now)
	if _, err := svc.Overview(ctx, "/repo"); err == nil || !errors.Is(err, sentinel) {
		t.Errorf("list sessions error = %v, want wrapped %v", err, sentinel)
	} else if got := err.Error(); got != "list sessions: nope" {
		t.Errorf("list sessions error text = %q", got)
	}

	svc = New(g, &fakeSessions{}, &fakeRuns{err: sentinel}, fakeTurns{}, time.Now)
	if _, err := svc.Overview(ctx, "/repo"); err == nil || !errors.Is(err, sentinel) {
		t.Errorf("list runs error = %v, want wrapped %v", err, sentinel)
	} else if got := err.Error(); got != "list runs: nope" {
		t.Errorf("list runs error text = %q", got)
	}
}
