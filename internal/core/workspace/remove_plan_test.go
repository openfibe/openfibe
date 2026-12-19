package workspace

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// rmService — Service с реальными зависимостями и заданными заглушками.
func rmService(t *testing.T, sess Sessions, runs Runs, turns ActiveTurns) *Service {
	t.Helper()
	return New(NewGit(nil), sess, runs, turns, time.Now).
		WithInspector(NewInspector(nil)).
		WithRemoveOps(NewRemoveOps(nil))
}

// rmFindWarning ищет предупреждение заданного вида в списке.
func rmFindWarning(t *testing.T, ws []Warning, kind WarningKind) Warning {
	t.Helper()
	for _, w := range ws {
		if w.Kind == kind {
			return w
		}
	}
	t.Fatalf("warning %q not found in %+v", kind, ws)
	return Warning{}
}

// Чистая связанная копия: план без принуждения, предупреждение только
// об игнорируемых файлах; удаление снимает каталог и регистрацию, ветка
// остаётся.
func TestRemovePlanCleanAndRemove(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)
	commitFile(t, ctx, wt, "b.txt", "b\n")
	realGit(t, ctx, repo, "merge", "w")

	svc := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{})
	plan, err := svc.PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if plan.Path != evalp(t, wt) {
		t.Errorf("plan.Path = %q, want %q", plan.Path, evalp(t, wt))
	}
	if plan.Force {
		t.Error("plan.Force = true, want false for a clean worktree")
	}
	if plan.Branch != "w" {
		t.Errorf("plan.Branch = %q, want w", plan.Branch)
	}
	if plan.HEAD == "" {
		t.Error("plan.HEAD is empty")
	}
	if len(plan.Warnings) != 1 || plan.Warnings[0].Kind != WarningLosesIgnored {
		t.Errorf("warnings = %+v, want only loses_ignored", plan.Warnings)
	}

	// Путь нормализуем до удаления: после него EvalSymlinks не найдёт каталог.
	wtNorm := evalp(t, wt)
	if err := svc.RemoveWorktree(ctx, repo, plan); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree dir still exists: %v", err)
	}
	res, err := gitx.Run(ctx, repo, nil, nil, "worktree", "list")
	if err != nil {
		t.Fatalf("worktree list: %v", err)
	}
	if strings.Contains(string(res.Stdout), wtNorm) {
		t.Errorf("registration remains: %s", res.Stdout)
	}
	if _, err := gitx.Run(ctx, repo, nil, nil, "rev-parse", "refs/heads/w"); err != nil {
		t.Errorf("branch w must survive removal: %v", err)
	}
}

// Отказы плана: основная копия, текущая копия, заблокированная и занятая.
func TestRemovePlanRefusals(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)

	// Основная копия.
	_, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, repo)
	requireRefusal(t, err, RefusalMainWorktree)

	// Текущая копия: dir — сам каталог ворктри.
	_, err = rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, wt, wt)
	requireRefusal(t, err, RefusalCurrentWorktree)

	// Заблокированная копия.
	realGit(t, ctx, repo, "worktree", "lock", wt)
	_, err = rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, wt)
	requireRefusal(t, err, RefusalLocked)

	// Занятая сессией с текущим ходом агента.
	wt2 := filepath.Join(tmp, "wt2")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w2", wt2)
	sessions := &fakeSessions{list: []Session{{ID: "s1", Repo: wt2, UpdatedAt: time.Now()}}}
	_, err = rmService(t, sessions, &fakeRuns{}, fakeTurns{active: []string{"s1"}}).
		PlanRemove(ctx, repo, wt2)
	ref := requireRefusal(t, err, RefusalBusy)
	if ref.By != "turn" || ref.RunID != 0 {
		t.Errorf("busy = by %q run %d, want turn 0", ref.By, ref.RunID)
	}
}

// Изменённая копия: отслеживаемый файл и неотслеживаемый вместе дают
// uncommitted_changes со счётчиком всех записей.
func TestRemovePlanUncommittedChanges(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)
	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "u.txt"), []byte("u\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, wt)
	ref := requireRefusal(t, err, RefusalUncommittedChanges)
	if ref.Count != 2 {
		t.Errorf("count = %d, want 2 (tracked and untracked)", ref.Count)
	}
}

// Ветка с двумя своими коммитами: предупреждение о невлитых коммитах.
func TestRemovePlanUnmergedCommits(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)
	commitFile(t, ctx, wt, "c1.txt", "c1\n")
	commitFile(t, ctx, wt, "c2.txt", "c2\n")

	plan, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Warnings) != 2 {
		t.Fatalf("warnings = %+v, want loses_ignored and unmerged_commits", plan.Warnings)
	}
	if plan.Warnings[0].Kind != WarningLosesIgnored {
		t.Errorf("warnings[0] = %+v, want loses_ignored", plan.Warnings[0])
	}
	u := plan.Warnings[1]
	if u.Kind != WarningUnmergedCommits || u.Count != 2 || u.Base != "main" {
		t.Errorf("unmerged = %+v, want count 2 base main", u)
	}
}

// Репозиторий без базовой ветки: предупреждение no_base.
func TestRemovePlanNoBase(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	// Единственная ветка — trunk: базы (main/master) нет.
	realGit(t, ctx, repo, "branch", "-m", "main", "trunk")
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)
	commitFile(t, ctx, wt, "c1.txt", "c1\n")

	plan, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Warnings) != 2 {
		t.Fatalf("warnings = %+v, want loses_ignored and no_base", plan.Warnings)
	}
	if plan.Warnings[0].Kind != WarningLosesIgnored || plan.Warnings[1].Kind != WarningNoBase {
		t.Errorf("warnings = %+v, want loses_ignored then no_base", plan.Warnings)
	}
}

// Отключённый HEAD: невлитые коммиты и достижимые только из HEAD.
func TestRemovePlanDetached(t *testing.T) {
	ctx := gitAvailable(t)

	// Два новых коммита вне веток: unmerged 2 и detached_unreachable 2.
	t.Run("orphan commits", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		initTestRepo(t, ctx, repo)
		wt := filepath.Join(tmp, "wt")
		realGit(t, ctx, repo, "worktree", "add", "--detach", wt)
		commitFile(t, ctx, wt, "c1.txt", "c1\n")
		commitFile(t, ctx, wt, "c2.txt", "c2\n")

		plan, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
			PlanRemove(ctx, repo, wt)
		if err != nil {
			t.Fatalf("plan: %v", err)
		}
		if plan.Branch != "" {
			t.Errorf("plan.Branch = %q, want empty for detached HEAD", plan.Branch)
		}
		if len(plan.Warnings) != 3 {
			t.Fatalf("warnings = %+v, want 3", plan.Warnings)
		}
		u := rmFindWarning(t, plan.Warnings, WarningUnmergedCommits)
		if u.Count != 2 || u.Base != "main" {
			t.Errorf("unmerged = %+v, want count 2 base main", u)
		}
		d := rmFindWarning(t, plan.Warnings, WarningDetachedUnreachable)
		if d.Count != 2 {
			t.Errorf("detached = %+v, want count 2", d)
		}
	})

	// Отключённый HEAD на вершине другой ветки g: только unmerged, коммиты
	// достижимы из ветки g.
	t.Run("detached at branch tip", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		initTestRepo(t, ctx, repo)
		// Коммит g1 есть только в ветке g, а не в базе main.
		realGit(t, ctx, repo, "switch", "-c", "g")
		commitFile(t, ctx, repo, "g1.txt", "g1\n")
		realGit(t, ctx, repo, "switch", "main")
		wt := filepath.Join(tmp, "wt")
		realGit(t, ctx, repo, "worktree", "add", "--detach", wt, "refs/heads/g")

		plan, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
			PlanRemove(ctx, repo, wt)
		if err != nil {
			t.Fatalf("plan: %v", err)
		}
		u := rmFindWarning(t, plan.Warnings, WarningUnmergedCommits)
		if u.Count != 1 || u.Base != "main" {
			t.Errorf("unmerged = %+v, want count 1 base main", u)
		}
		if i := slices.IndexFunc(plan.Warnings,
			func(w Warning) bool { return w.Kind == WarningDetachedUnreachable }); i >= 0 {
			t.Errorf("detached_unreachable must be absent: %+v", plan.Warnings)
		}
	})

	// Без базы и один достижимый только из HEAD коммит: no_base и
	// detached_unreachable 1.
	t.Run("no base one unreachable", func(t *testing.T) {
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		initTestRepo(t, ctx, repo)
		realGit(t, ctx, repo, "branch", "-m", "main", "trunk")
		wt := filepath.Join(tmp, "wt")
		realGit(t, ctx, repo, "worktree", "add", "--detach", wt)
		commitFile(t, ctx, wt, "c1.txt", "c1\n")

		plan, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
			PlanRemove(ctx, repo, wt)
		if err != nil {
			t.Fatalf("plan: %v", err)
		}
		if len(plan.Warnings) != 3 {
			t.Fatalf("warnings = %+v, want 3", plan.Warnings)
		}
		nb := rmFindWarning(t, plan.Warnings, WarningNoBase)
		if nb.Kind != WarningNoBase {
			t.Errorf("no_base = %+v", nb)
		}
		d := rmFindWarning(t, plan.Warnings, WarningDetachedUnreachable)
		if d.Count != 1 {
			t.Errorf("detached = %+v, want count 1", d)
		}
	})
}

// Роевая копия: завершённый прогон без сеансов и с изменениями — удаление
// с принуждением; нет прогона — swarm_link_unknown; proposed — отказ.
func TestRemovePlanSwarm(t *testing.T) {
	ctx := gitAvailable(t)
	newSwarm := func(t *testing.T) (string, string, string) {
		t.Helper()
		tmp := t.TempDir()
		repo := filepath.Join(tmp, "repo")
		initTestRepo(t, ctx, repo)
		swarmPath := filepath.Join(repo, ".fibe", "wt", "t-1-c1")
		if err := os.MkdirAll(filepath.Dir(swarmPath), 0o755); err != nil {
			t.Fatal(err)
		}
		realGit(t, ctx, repo, "worktree", "add", "--detach", swarmPath)
		if err := os.WriteFile(filepath.Join(swarmPath, "u.txt"), []byte("u\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return tmp, repo, swarmPath
	}
	sessions := func(repo string) *fakeSessions {
		return &fakeSessions{list: []Session{{ID: "S", Repo: repo, UpdatedAt: time.Now()}}}
	}

	// Завершённый прогон без сеансов копии: изменения допустимы с принуждением.
	_, repo, swarmPath := newSwarm(t)
	runs := &fakeRuns{list: []Run{{ID: 7, SessionID: "S", TaskID: "t-1", State: "failed"}}}
	svc := rmService(t, sessions(repo), runs, fakeTurns{})
	plan, err := svc.PlanRemove(ctx, repo, swarmPath)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if !plan.Force {
		t.Error("plan.Force = false, want true for a linked swarm worktree with changes")
	}
	if len(plan.Warnings) < 2 {
		t.Fatalf("warnings = %+v, want at least 2", plan.Warnings)
	}
	if plan.Warnings[0].Kind != WarningLosesChanges || plan.Warnings[0].Count != 1 {
		t.Errorf("warnings[0] = %+v, want loses_changes count 1", plan.Warnings[0])
	}
	if plan.Warnings[1].Kind != WarningLosesIgnored {
		t.Errorf("warnings[1] = %+v, want loses_ignored", plan.Warnings[1])
	}
	if err := svc.RemoveWorktree(ctx, repo, plan); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(swarmPath); !os.IsNotExist(err) {
		t.Errorf("swarm dir still exists: %v", err)
	}

	// Прогон не найден: связь роя неизвестна.
	_, repo, swarmPath = newSwarm(t)
	_, err = rmService(t, sessions(repo), &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, swarmPath)
	ref := requireRefusal(t, err, RefusalSwarmLinkUnknown)
	if ref.Reason != "no_record" {
		t.Errorf("reason = %q, want no_record", ref.Reason)
	}

	// Прогон в состоянии proposed: удаление запрещено.
	_, repo, swarmPath = newSwarm(t)
	runs = &fakeRuns{list: []Run{{ID: 7, SessionID: "S", TaskID: "t-1", State: "proposed"}}}
	_, err = rmService(t, sessions(repo), runs, fakeTurns{}).
		PlanRemove(ctx, repo, swarmPath)
	ref = requireRefusal(t, err, RefusalSwarmRunProtected)
	if ref.RunID != 7 || ref.State != "proposed" {
		t.Errorf("run %d state %q, want 7 proposed", ref.RunID, ref.State)
	}
}

// Вложенная копия: удаление родителя запрещено, пока внутри есть ворктри.
func TestRemovePlanNested(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)
	inner := filepath.Join(wt, "inner")
	realGit(t, ctx, repo, "worktree", "add", "-b", "inner", inner)

	_, err := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}).
		PlanRemove(ctx, repo, wt)
	ref := requireRefusal(t, err, RefusalNestedWorktree)
	if ref.Path != evalp(t, inner) {
		t.Errorf("path = %q, want %q", ref.Path, evalp(t, inner))
	}
}

// План устаревает: новые изменения дают uncommitted_changes, новый коммит —
// state_changed; каталог копии остаётся.
func TestRemoveWorktreeStateChanges(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)

	svc := rmService(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{})
	plan, err := svc.PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}

	// Новое неотслеживаемое состояние: отказ uncommitted_changes.
	if err := os.WriteFile(filepath.Join(wt, "u.txt"), []byte("u\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err = svc.RemoveWorktree(ctx, repo, plan)
	if err == nil {
		t.Fatal("remove must fail after new changes")
	}
	ref := requireRefusal(t, err, RefusalUncommittedChanges)
	if ref.Count != 1 {
		t.Errorf("count = %d, want 1", ref.Count)
	}
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("worktree dir must stay: %v", err)
	}

	// План заново (без u.txt), затем коммит на ветке копии: HEAD изменился.
	if err := os.Remove(filepath.Join(wt, "u.txt")); err != nil {
		t.Fatal(err)
	}
	plan, err = svc.PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	commitFile(t, ctx, wt, "n.txt", "n\n")
	err = svc.RemoveWorktree(ctx, repo, plan)
	requireRefusal(t, err, RefusalStateChanged)
	if _, err := os.Stat(wt); err != nil {
		t.Errorf("worktree dir must stay: %v", err)
	}
}

// rmLockRecorder — заглушка CopyLocks с журналом событий.
type rmLockRecorder struct {
	events *[]string
}

func (l *rmLockRecorder) LockCopy(_ context.Context, root string) (func(), error) {
	*l.events = append(*l.events, "lock:"+root)
	return func() { *l.events = append(*l.events, "unlock:"+root) }, nil
}

// rmOpsRecorder — обёртка RemoveOps: удаление попадает в журнал событий.
type rmOpsRecorder struct {
	inner  RemoveOps
	events *[]string
}

func (o *rmOpsRecorder) RemoveWorktree(ctx context.Context, dir, wtPath string, force bool) error {
	*o.events = append(*o.events, "remove:"+wtPath)
	return o.inner.RemoveWorktree(ctx, dir, wtPath, force)
}

func (o *rmOpsRecorder) CountUnmerged(ctx context.Context, dir, head, baseRef string) (int, error) {
	return o.inner.CountUnmerged(ctx, dir, head, baseRef)
}

func (o *rmOpsRecorder) CountUnreachable(ctx context.Context, dir, oid, baseRef string) (int, error) {
	return o.inner.CountUnreachable(ctx, dir, oid, baseRef)
}

// Замок копии: LockCopy с нормализованным путём до удаления и unlock после.
func TestRemoveWorktreeCopyLock(t *testing.T) {
	ctx := gitAvailable(t)
	tmp := t.TempDir()
	repo := filepath.Join(tmp, "repo")
	initTestRepo(t, ctx, repo)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, repo, "worktree", "add", "-b", "w", wt)

	var events []string
	svc := New(NewGit(nil), &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now).
		WithInspector(NewInspector(nil)).
		WithRemoveOps(&rmOpsRecorder{inner: NewRemoveOps(nil), events: &events}).
		WithCopyLocks(&rmLockRecorder{events: &events})
	plan, err := svc.PlanRemove(ctx, repo, wt)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	wtNorm := evalp(t, wt)
	if err := svc.RemoveWorktree(ctx, repo, plan); err != nil {
		t.Fatalf("remove: %v", err)
	}
	want := []string{"lock:" + wtNorm, "remove:" + wtNorm, "unlock:" + wtNorm}
	if !slices.Equal(events, want) {
		t.Errorf("events = %q, want %q", events, want)
	}
}
