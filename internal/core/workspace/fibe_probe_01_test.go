package workspace_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// Общие заглушки для проб 01-04 (префикс pa).
type paGit struct {
	top         string
	bare        bool
	head        map[string]gitx.HeadState
	headErr     map[string]error
	branches    []gitx.LocalBranch
	brErr       error
	wts         []gitx.WorktreeEntry
	wtErr       error
	commit      map[string]time.Time
	commitErr   map[string]error
	reg         map[string]time.Time
	regErr      error
	headCalls   []string
	commitCalls []string
}

func (g *paGit) Inside(ctx context.Context, dir string) (bool, bool, string, error) {
	return true, g.bare, g.top, nil
}

func (g *paGit) HeadState(ctx context.Context, dir string) (gitx.HeadState, error) {
	g.headCalls = append(g.headCalls, dir)
	if e := g.headErr[dir]; e != nil {
		return gitx.HeadState{}, e
	}
	if h, ok := g.head[dir]; ok {
		return h, nil
	}
	return gitx.HeadState{Branch: "main"}, nil
}

func (g *paGit) LocalBranches(ctx context.Context, dir string) ([]gitx.LocalBranch, error) {
	return g.branches, g.brErr
}

func (g *paGit) Worktrees(ctx context.Context, dir string) ([]gitx.WorktreeEntry, error) {
	return g.wts, g.wtErr
}

func (g *paGit) RegisteredAt(ctx context.Context, dir string) (time.Time, bool, error) {
	t, ok := g.reg[dir]
	if g.regErr != nil {
		return t, ok, g.regErr
	}
	return t, ok, nil
}

func (g *paGit) CommitTime(ctx context.Context, dir, rev string) (time.Time, error) {
	g.commitCalls = append(g.commitCalls, dir)
	if e := g.commitErr[dir]; e != nil {
		return time.Time{}, e
	}
	return g.commit[dir], nil
}

type paSess struct {
	l   []workspace.Session
	err error
}

func (s paSess) ListSessions(ctx context.Context) ([]workspace.Session, error) { return s.l, s.err }

type paRuns struct {
	l   []workspace.Run
	err error
}

func (s paRuns) ListRuns(ctx context.Context) ([]workspace.Run, error) { return s.l, s.err }

type paTurns []string

func (t paTurns) ActiveSessions() []string { return t }

func paSvc(g *paGit, s paSess, r paRuns, t paTurns) *workspace.Service {
	return workspace.New(g, s, r, t, time.Now)
}

func paFind(t *testing.T, o workspace.Overview, p string) workspace.Worktree {
	t.Helper()
	for _, w := range o.Worktrees {
		if w.Path == p {
			return w
		}
	}
	t.Fatalf("worktree %s not found in %+v", p, o.Worktrees)
	return workspace.Worktree{}
}

// Занятость: приоритет turn над run, минимальный ID, чужие сессии не считаются.
func TestProbeBusyPriorityAndLowestRun(t *testing.T) {
	g := &paGit{top: "/repo", wts: []gitx.WorktreeEntry{{Path: "/repo", Main: true, Branch: "main"}}}
	sess := paSess{l: []workspace.Session{{ID: "a", Repo: "/repo"}, {ID: "b", Repo: "/repo"}, {ID: "x", Repo: "/other"}}}
	runs := paRuns{l: []workspace.Run{
		{ID: 9, SessionID: "b", State: "running"},
		{ID: 3, SessionID: "x", State: "running"},
		{ID: 5, SessionID: "a", State: "queued"},
		{ID: 2, SessionID: "a", State: "finished"},
		{ID: 7, SessionID: "a", State: "trying"},
	}}
	o, err := paSvc(g, sess, runs, nil).Overview(context.Background(), "/repo")
	if err != nil {
		t.Fatal(err)
	}
	b := paFind(t, o, "/repo").Busy
	if b.Kind != "working" || b.By != "run" || b.RunID != 5 {
		t.Fatalf("busy = %+v", b)
	}
	o, err = paSvc(g, sess, runs, paTurns{"b"}).Overview(context.Background(), "/repo")
	if err != nil {
		t.Fatal(err)
	}
	b = paFind(t, o, "/repo").Busy
	if b.Kind != "working" || b.By != "turn" || b.RunID != 0 {
		t.Fatalf("busy = %+v", b)
	}
	// Активный turn чужой сессии не влияет.
	o, _ = paSvc(g, sess, paRuns{}, paTurns{"x"}).Overview(context.Background(), "/repo")
	if b := paFind(t, o, "/repo").Busy; b.Kind != "open" {
		t.Fatalf("busy = %+v", b)
	}
}

func TestProbeRefusalError(t *testing.T) {
	cause := errors.New("boom cause")
	r := &workspace.Refusal{Kind: "busy", Err: cause}
	if !errors.Is(r, cause) || r.Unwrap() != cause {
		t.Fatal("unwrap")
	}
	msg := r.Error()
	if !strings.Contains(msg, "busy") || !strings.Contains(msg, "boom cause") {
		t.Fatalf("msg %q", msg)
	}
	if m := (&workspace.Refusal{Kind: "dir_exists"}).Error(); !strings.Contains(m, "dir_exists") {
		t.Fatalf("msg %q", m)
	}
}
