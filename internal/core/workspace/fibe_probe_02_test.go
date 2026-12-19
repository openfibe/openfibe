package workspace_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// Проба 02: границы порогов давности (24ч для merged, 14 суток для no_activity)
// и условия пропуска причины merged.

var pbNow = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

type pbGit struct {
	wts    []gitx.WorktreeEntry
	commit map[string]time.Time
}

func (g *pbGit) Inside(context.Context, string) (bool, bool, string, error) {
	return true, false, "/r", nil
}
func (g *pbGit) HeadState(context.Context, string) (gitx.HeadState, error) {
	return gitx.HeadState{Branch: "main"}, nil
}
func (g *pbGit) LocalBranches(context.Context, string) ([]gitx.LocalBranch, error) {
	return []gitx.LocalBranch{{Name: "main", SHA: "h0"}}, nil
}
func (g *pbGit) Worktrees(context.Context, string) ([]gitx.WorktreeEntry, error) { return g.wts, nil }
func (g *pbGit) RegisteredAt(context.Context, string) (time.Time, bool, error) {
	return time.Time{}, false, nil
}
func (g *pbGit) CommitTime(_ context.Context, d, _ string) (time.Time, error) {
	return g.commit[d], nil
}

type pbSess struct{ l []workspace.Session }

func (s pbSess) ListSessions(context.Context) ([]workspace.Session, error) { return s.l, nil }

type pbRuns struct{}

func (pbRuns) ListRuns(context.Context) ([]workspace.Run, error) { return nil, nil }

type pbTurns struct{}

func (pbTurns) ActiveSessions() []string { return nil }

type pbInsp struct {
	baseOK    bool
	baseErr   error
	mergedErr error
	merged    bool
}

func (i *pbInsp) DetectBase(context.Context, string) (gitx.BaseBranch, bool, error) {
	return gitx.BaseBranch{Ref: "refs/heads/main", Name: "main", Short: "main"}, i.baseOK, i.baseErr
}
func (i *pbInsp) IsMerged(context.Context, string, string, string) (bool, error) {
	return i.merged, i.mergedErr
}
func (i *pbInsp) Registration(context.Context, string, string) (string, time.Time, bool, error) {
	return "", time.Time{}, false, nil
}

func pbRun(t *testing.T, e gitx.WorktreeEntry, age time.Duration, sess []workspace.Session, in *pbInsp) (workspace.Overview, workspace.Worktree) {
	t.Helper()
	g := &pbGit{
		wts:    []gitx.WorktreeEntry{{Path: "/r", HEAD: "h0", Branch: "main", Main: true}, e},
		commit: map[string]time.Time{e.Path: pbNow.Add(-age)},
	}
	svc := workspace.New(g, pbSess{sess}, pbRuns{}, pbTurns{}, func() time.Time { return pbNow }).WithInspector(in)
	ov, err := svc.Overview(context.Background(), "/r")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ov.Worktrees {
		if w.Path == e.Path {
			return ov, w
		}
	}
	t.Fatal("worktree missing")
	return ov, workspace.Worktree{}
}

func TestProbe02Boundaries(t *testing.T) {
	e := gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"}
	h := time.Hour
	d := 24 * time.Hour

	// Ровно 24ч — merged; чуть меньше — нет.
	if _, w := pbRun(t, e, 24*h, nil, &pbInsp{baseOK: true, merged: true}); w.Stale == nil || w.Stale.Kind != workspace.StaleMerged {
		t.Fatalf("24h: %+v", w.Stale)
	}
	if _, w := pbRun(t, e, 24*h-time.Second, nil, &pbInsp{baseOK: true, merged: true}); w.Stale != nil {
		t.Fatalf("23h59: %+v", w.Stale)
	}
	// Ровно 14 суток без merged — ещё не no_activity; чуть больше — Days 14.
	if _, w := pbRun(t, e, 14*d, nil, &pbInsp{baseOK: true}); w.Stale != nil {
		t.Fatalf("14d: %+v", w.Stale)
	}
	_, w := pbRun(t, e, 14*d+time.Second, nil, &pbInsp{baseOK: true})
	if w.Stale == nil || w.Stale.Kind != workspace.StaleNoActivity || w.Stale.Days != 14 {
		t.Fatalf("14d+1s: %+v", w.Stale)
	}
	// Своя сессия блокирует no_activity.
	sess := []workspace.Session{{ID: "S", Repo: "/r-wt", UpdatedAt: pbNow.Add(-20 * d)}}
	if _, w := pbRun(t, e, 30*d, sess, &pbInsp{baseOK: true}); w.Stale != nil {
		t.Fatalf("with session: %+v", w.Stale)
	}
	// Без инспектора no_activity работает.
	g := &pbGit{wts: []gitx.WorktreeEntry{{Path: "/r", Branch: "main", Main: true}, e},
		commit: map[string]time.Time{"/r-wt": pbNow.Add(-20 * d)}}
	ov, err := workspace.New(g, pbSess{}, pbRuns{}, pbTurns{}, func() time.Time { return pbNow }).Overview(context.Background(), "/r")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ov.Worktrees {
		if w.Path == "/r-wt" && (w.Stale == nil || w.Stale.Days != 20) {
			t.Fatalf("no inspector: %+v", w.Stale)
		}
	}
	if ov.Base != "" {
		t.Fatalf("Base = %q", ov.Base)
	}
}

func TestProbe02SkipMerged(t *testing.T) {
	d := 24 * time.Hour
	// Ветка равна base.Short — не merged.
	if _, w := pbRun(t, gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "main"}, 3*d, nil, &pbInsp{baseOK: true, merged: true}); w.Stale != nil {
		t.Fatalf("on base branch: %+v", w.Stale)
	}
	// Пустой HEAD — не merged.
	if _, w := pbRun(t, gitx.WorktreeEntry{Path: "/r-wt", Branch: "f"}, 3*d, nil, &pbInsp{baseOK: true, merged: true}); w.Stale != nil {
		t.Fatalf("empty head: %+v", w.Stale)
	}
	// Ошибки инспектора пропускают причину; дальше работает no_activity.
	_, w := pbRun(t, gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"}, 20*d, nil,
		&pbInsp{baseOK: true, mergedErr: errors.New("boom"), merged: true})
	if w.Stale == nil || w.Stale.Kind != workspace.StaleNoActivity {
		t.Fatalf("merged err: %+v", w.Stale)
	}
	ov, w := pbRun(t, gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"}, 3*d, nil,
		&pbInsp{baseOK: true, baseErr: errors.New("boom"), merged: true})
	if w.Stale != nil || ov.Base != "" {
		t.Fatalf("base err: %+v base=%q", w.Stale, ov.Base)
	}
	// База не найдена.
	if ov, w := pbRun(t, gitx.WorktreeEntry{Path: "/r-wt", HEAD: "h1", Branch: "f"}, 3*d, nil, &pbInsp{merged: true}); w.Stale != nil || ov.Base != "" {
		t.Fatalf("no base: %+v %q", w.Stale, ov.Base)
	}
}
