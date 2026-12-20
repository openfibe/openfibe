package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// newPruneRepo создаёт репозиторий с одним коммитом в t.TempDir; путь раскрыт.
func newPruneRepo(t *testing.T, ctx context.Context) string {
	t.Helper()
	tmp := t.TempDir()
	realGit(t, ctx, tmp, "init", "-b", "main")
	realGit(t, ctx, tmp, "config", "user.name", "tester")
	realGit(t, ctx, tmp, "config", "user.email", "tester@example.com")
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, tmp, "add", "a.txt")
	realGit(t, ctx, tmp, "commit", "-m", "init")
	return evalp(t, tmp)
}

// newPruneSvc собирает Service над настоящим Git/Inspector/PruneOps и
// заглушками Sessions/Runs/ActiveTurns.
func newPruneSvc(t *testing.T, sessions *fakeSessions, runs *fakeRuns, turns *fakeTurns) *Service {
	t.Helper()
	return New(NewGit(nil), sessions, runs, turns, time.Now).
		WithInspector(NewInspector(nil)).
		WithPruneOps(NewPruneOps(nil))
}

// pruneRegisteredPaths — нормализованные отсортированные пути зарегистрированных копий.
func pruneRegisteredPaths(t *testing.T, ctx context.Context, dir string) []string {
	t.Helper()
	entries, err := NewGit(nil).Worktrees(ctx, dir)
	if err != nil {
		t.Fatalf("worktrees: %v", err)
	}
	paths := make([]string, 0, len(entries))
	for _, e := range entries {
		paths = append(paths, normalize(e.Path))
	}
	sort.Strings(paths)
	return paths
}

// requirePruneRefusal — отказ *Refusal с заданными kind, path и reason.
func requirePruneRefusal(t *testing.T, err error, kind RefusalKind, path, reason string) {
	t.Helper()
	if err == nil {
		t.Fatal("ожидался отказ, получена nil")
	}
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("ошибка %v не *Refusal", err)
	}
	if ref.Kind != kind {
		t.Errorf("kind = %q, want %q", ref.Kind, kind)
	}
	if path != "" && ref.Path != path {
		t.Errorf("path = %q, want %q", ref.Path, path)
	}
	if reason != "" && ref.Reason != reason {
		t.Errorf("reason = %q, want %q", ref.Reason, reason)
	}
}

// Две пропавшие копии в плане, третья цела: PlanPrune находит w1 и w2,
// PruneMissing чистит их без предупреждений; список — main и w3.
func TestPlanPruneMissingWorktrees(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w1, w2, w3 := filepath.Join(main, "w1"), filepath.Join(main, "w2"), filepath.Join(main, "w3")
	for _, d := range []string{w1, w2, w3} {
		realGit(t, ctx, main, "worktree", "add", d, "-b", filepath.Base(d))
	}
	if err := os.RemoveAll(w1); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(w2); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if !slices.Equal(plan.Paths, []string{w1, w2}) {
		t.Errorf("plan.Paths = %v, want [%s %s]", plan.Paths, w1, w2)
	}
	if len(plan.Warnings) != 0 {
		t.Errorf("plan.Warnings = %+v, want пусто", plan.Warnings)
	}

	notPruned, err := svc.PruneMissing(ctx, main, plan)
	if err != nil {
		t.Fatalf("PruneMissing: %v", err)
	}
	if len(notPruned) != 0 {
		t.Errorf("notPruned = %+v, want пусто", notPruned)
	}
	want := []string{main, w3}
	sort.Strings(want)
	if got := pruneRegisteredPaths(t, ctx, main); !slices.Equal(got, want) {
		t.Errorf("registered = %v, want %v", got, want)
	}
}

// План по w1; затем w2 тоже удалена: отказ unexpected, ничего не очищено.
func TestPruneMissingUnexpectedOnDelete(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w1, w2 := filepath.Join(main, "w1"), filepath.Join(main, "w2")
	for _, d := range []string{w1, w2} {
		realGit(t, ctx, main, "worktree", "add", d, "-b", filepath.Base(d))
	}
	if err := os.RemoveAll(w1); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if !slices.Equal(plan.Paths, []string{w1}) {
		t.Fatalf("plan.Paths = %v, want [%s]", plan.Paths, w1)
	}
	if err := os.RemoveAll(w2); err != nil {
		t.Fatal(err)
	}

	_, err = svc.PruneMissing(ctx, main, plan)
	requirePruneRefusal(t, err, RefusalPruneBlocked, w2, "unexpected")

	want := []string{main, w1, w2}
	sort.Strings(want)
	if got := pruneRegisteredPaths(t, ctx, main); !slices.Equal(got, want) {
		t.Errorf("registered = %v, want %v (w1 всё ещё зарегистрирована)", got, want)
	}
}

// Копия с удалённым .git (каталог на месте) — отказ existing_dir в плане.
func TestPlanPruneBrokenExistingDir(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w4 := filepath.Join(main, "w4")
	realGit(t, ctx, main, "worktree", "add", w4, "-b", "w4")
	if err := os.Remove(filepath.Join(w4, ".git")); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	_, err := svc.PlanPrune(ctx, main)
	requirePruneRefusal(t, err, RefusalPruneBlocked, w4, "existing_dir")
}

// gitdir-файл пропавшей регистрации удалён: git_failed, ничего не очищено.
func TestPruneMissingGitdirGone(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w1, w2, w3 := filepath.Join(main, "w1"), filepath.Join(main, "w2"), filepath.Join(main, "w3")
	for _, d := range []string{w1, w2, w3} {
		realGit(t, ctx, main, "worktree", "add", d, "-b", filepath.Base(d))
	}
	if err := os.RemoveAll(w1); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if !slices.Equal(plan.Paths, []string{w1}) {
		t.Fatalf("plan.Paths = %v, want [%s]", plan.Paths, w1)
	}
	if err := os.Remove(filepath.Join(main, ".git", "worktrees", "w1", "gitdir")); err != nil {
		t.Fatal(err)
	}

	_, err = svc.PruneMissing(ctx, main, plan)
	if err == nil {
		t.Fatal("ожидался git_failed, получена nil")
	}
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("ошибка %v не *Refusal", err)
	}
	if ref.Kind != RefusalGitFailed {
		t.Errorf("kind = %q, want %q", ref.Kind, RefusalGitFailed)
	}
	// Ничего не очищено: каталоги регистраций на месте (git не показывает
	// регистрацию без gitdir в worktree list, поэтому сверяем каталоги).
	for _, id := range []string{"w1", "w2", "w3"} {
		if _, err := os.Stat(filepath.Join(main, ".git", "worktrees", id)); err != nil {
			t.Errorf("registration %s removed: %v", id, err)
		}
	}
	want := []string{main, w2, w3}
	sort.Strings(want)
	if got := pruneRegisteredPaths(t, ctx, main); !slices.Equal(got, want) {
		t.Errorf("registered = %v, want %v", got, want)
	}
}

// План по [w1, w2]; затем внешний git worktree prune --expire now снимает обе:
// PruneMissing — nil ошибка, без notPruned.
func TestPruneMissingAlreadyPrunedExternally(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w1, w2, w3 := filepath.Join(main, "w1"), filepath.Join(main, "w2"), filepath.Join(main, "w3")
	for _, d := range []string{w1, w2, w3} {
		realGit(t, ctx, main, "worktree", "add", d, "-b", filepath.Base(d))
	}
	if err := os.RemoveAll(w1); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(w2); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if !slices.Equal(plan.Paths, []string{w1, w2}) {
		t.Fatalf("plan.Paths = %v, want [%s %s]", plan.Paths, w1, w2)
	}
	realGit(t, ctx, main, "worktree", "prune", "--expire", "now")

	notPruned, err := svc.PruneMissing(ctx, main, plan)
	if err != nil {
		t.Fatalf("PruneMissing: %v", err)
	}
	if len(notPruned) != 0 {
		t.Errorf("notPruned = %+v, want пусто", notPruned)
	}
	want := []string{main, w3}
	sort.Strings(want)
	if got := pruneRegisteredPaths(t, ctx, main); !slices.Equal(got, want) {
		t.Errorf("registered = %v, want %v", got, want)
	}
}

// Заблокированная пропавшая копия не попадает в план и остаётся зарегистрирована.
func TestPlanPruneLockedMissingNotCandidate(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	w1 := filepath.Join(main, "w1")
	realGit(t, ctx, main, "worktree", "add", w1, "-b", "w1")
	realGit(t, ctx, main, "worktree", "lock", w1)
	if err := os.RemoveAll(w1); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if len(plan.Paths) != 0 {
		t.Errorf("plan.Paths = %v, want пусто (locked не кандидат)", plan.Paths)
	}
	notPruned, err := svc.PruneMissing(ctx, main, plan)
	if err != nil {
		t.Fatalf("PruneMissing: %v", err)
	}
	if len(notPruned) != 0 {
		t.Errorf("notPruned = %+v, want пусто", notPruned)
	}
	if got := pruneRegisteredPaths(t, ctx, main); !slices.Contains(got, w1) {
		t.Errorf("registered = %v, want содержит %s (locked остаётся)", got, w1)
	}
}

// Пропавшая detached-копия с HEAD вне веток — предупреждение detached_unreachable.
func TestPlanPruneDetachedUnreachable(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	d := filepath.Join(main, "det")
	realGit(t, ctx, main, "worktree", "add", "--detach", d, "main")
	if err := os.WriteFile(filepath.Join(d, "c.txt"), []byte("c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, d, "add", "c.txt")
	realGit(t, ctx, d, "commit", "-m", "detached only")
	if err := os.RemoveAll(d); err != nil {
		t.Fatal(err)
	}

	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	plan, err := svc.PlanPrune(ctx, main)
	if err != nil {
		t.Fatalf("PlanPrune: %v", err)
	}
	if !slices.Contains(plan.Paths, d) {
		t.Errorf("plan.Paths = %v, want содержит %s", plan.Paths, d)
	}
	if len(plan.Warnings) != 1 {
		t.Fatalf("warnings = %+v, want одно предупреждение", plan.Warnings)
	}
	warn := plan.Warnings[0]
	if warn.Kind != WarningDetachedUnreachable {
		t.Errorf("warning kind = %q, want %q", warn.Kind, WarningDetachedUnreachable)
	}
	if warn.Count != 1 {
		t.Errorf("warning count = %d, want 1", warn.Count)
	}
	if warn.Path != d {
		t.Errorf("warning path = %q, want %q", warn.Path, d)
	}
}

// Пропавшая роевая копия без прогона — unknown_link; с бегущим прогоном — busy.
func TestPlanPruneSwarmWorktree(t *testing.T) {
	if err := gitx.Installed(); err != nil {
		t.Skipf("git is not installed: %v", err)
	}
	ctx := context.Background()
	main := newPruneRepo(t, ctx)
	p := filepath.Join(main, ".fibe", "wt", "t-9-x")
	realGit(t, ctx, main, "worktree", "add", p, "-b", "sw9")
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}

	// Без прогона: ссылка неизвестна.
	svc := newPruneSvc(t, &fakeSessions{}, &fakeRuns{}, &fakeTurns{})
	_, err := svc.PlanPrune(ctx, main)
	requirePruneRefusal(t, err, RefusalPruneBlocked, p, "unknown_link")

	// С бегущим прогоном роя: копия занята.
	svcBusy := newPruneSvc(t,
		&fakeSessions{list: []Session{{ID: "S", Repo: main}}},
		&fakeRuns{list: []Run{{ID: 9, SessionID: "S", TaskID: "t-9", State: "running"}}},
		&fakeTurns{})
	_, err = svcBusy.PlanPrune(ctx, main)
	requirePruneRefusal(t, err, RefusalPruneBlocked, p, "busy")
}
