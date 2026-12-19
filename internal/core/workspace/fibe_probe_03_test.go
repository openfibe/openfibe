package workspace_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// Проба 03: Missing/Broken — git не запускается в каталоге, регистрация из Inspector.

var pcNow = time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)

type pcGit struct {
	wts   []gitx.WorktreeEntry
	calls map[string]int
}

func (g *pcGit) Inside(context.Context, string) (bool, bool, string, error) {
	return true, false, "/r", nil
}
func (g *pcGit) HeadState(_ context.Context, d string) (gitx.HeadState, error) {
	g.calls[d]++
	return gitx.HeadState{Branch: "main"}, nil
}
func (g *pcGit) LocalBranches(context.Context, string) ([]gitx.LocalBranch, error) {
	return []gitx.LocalBranch{{Name: "main", SHA: "h0"}}, nil
}
func (g *pcGit) Worktrees(context.Context, string) ([]gitx.WorktreeEntry, error) { return g.wts, nil }
func (g *pcGit) RegisteredAt(_ context.Context, d string) (time.Time, bool, error) {
	g.calls[d]++
	return pcNow.Add(-time.Hour), true, nil
}
func (g *pcGit) CommitTime(_ context.Context, d string, _ string) (time.Time, error) {
	g.calls[d]++
	return pcNow.Add(-time.Hour), nil
}

type pcSess struct{}

func (pcSess) ListSessions(context.Context) ([]workspace.Session, error) { return nil, nil }

type pcRuns struct{}

func (pcRuns) ListRuns(context.Context) ([]workspace.Run, error) { return nil, nil }

type pcTurns struct{}

func (pcTurns) ActiveSessions() []string { return nil }

type pcInsp struct {
	ids  map[string]string
	at   map[string]time.Time
	errs map[string]error
	seen []string
}

func (i *pcInsp) DetectBase(context.Context, string) (gitx.BaseBranch, bool, error) {
	return gitx.BaseBranch{}, false, nil
}
func (i *pcInsp) IsMerged(context.Context, string, string, string) (bool, error) { return false, nil }
func (i *pcInsp) Registration(_ context.Context, dir, wt string) (string, time.Time, bool, error) {
	i.seen = append(i.seen, dir)
	if e := i.errs[wt]; e != nil {
		return "", time.Time{}, false, e
	}
	id, ok := i.ids[wt]
	return id, i.at[wt], ok, nil
}

func TestProbe03MissingAndBroken(t *testing.T) {
	missing := "/nonexistent-probe/wt-missing"
	broken := "/nonexistent-probe/wt-broken"
	g := &pcGit{calls: map[string]int{}, wts: []gitx.WorktreeEntry{
		{Path: "/r", HEAD: "h0", Branch: "main", Main: true},
		{Path: missing, HEAD: "h1", Branch: "a", Prunable: true},
		{Path: broken, HEAD: "h2", Branch: "b", Prunable: true},
	}}
	regAt := pcNow.Add(-5 * 24 * time.Hour)
	in := &pcInsp{ids: map[string]string{missing: "x1"}, at: map[string]time.Time{missing: regAt}}
	svc := workspace.New(g, pcSess{}, pcRuns{}, pcTurns{}, func() time.Time { return pcNow }).WithInspector(in)
	ov, err := svc.Overview(context.Background(), "/r")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range ov.Worktrees {
		if w.Path == missing {
			if !w.Missing || w.ID != "x1" || !w.Activity.Equal(regAt) {
				t.Fatalf("missing: %+v", w)
			}
			if w.Stale == nil || w.Stale.Kind != workspace.StaleMissing {
				t.Fatalf("missing stale: %+v", w.Stale)
			}
		}
	}
	if g.calls[missing] != 0 {
		t.Fatalf("git called %d times on missing path", g.calls[missing])
	}
	for _, d := range in.seen {
		if d == missing || d == broken {
			t.Fatalf("Registration run in wt dir %s", d)
		}
	}
	if len(in.seen) == 0 {
		t.Fatal("Registration not called")
	}
}

func TestProbe03RegistrationNotFoundOrError(t *testing.T) {
	missing := "/nonexistent-probe/wt-missing"
	g := &pcGit{calls: map[string]int{}, wts: []gitx.WorktreeEntry{
		{Path: "/r", HEAD: "h0", Branch: "main", Main: true},
		{Path: missing, HEAD: "h1", Branch: "a", Prunable: true},
	}}
	for _, in := range []*pcInsp{
		{ids: map[string]string{}},
		{errs: map[string]error{missing: errors.New("io")}},
	} {
		ov, err := workspace.New(g, pcSess{}, pcRuns{}, pcTurns{}, func() time.Time { return pcNow }).
			WithInspector(in).Overview(context.Background(), "/r")
		if err != nil {
			t.Fatalf("overview must not fail: %v", err)
		}
		for _, w := range ov.Worktrees {
			if w.Path == missing {
				if w.ID != "" || !w.Activity.IsZero() {
					t.Fatalf("expected empty id/activity: %+v", w)
				}
				if w.Stale == nil || w.Stale.Kind != workspace.StaleMissing {
					t.Fatalf("stale: %+v", w.Stale)
				}
			}
		}
	}
	if g.calls[missing] != 0 {
		t.Fatalf("git called on missing: %d", g.calls[missing])
	}
}
