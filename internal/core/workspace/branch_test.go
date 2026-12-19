package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// brRepo — реальный репозиторий в t.TempDir(): ветка main, два отслеживаемых
// файла и первый коммит.
func brRepo(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	realGit(t, ctx, tmp, "init", "-b", "main")
	realGit(t, ctx, tmp, "config", "user.name", "tester")
	realGit(t, ctx, tmp, "config", "user.email", "tester@example.com")
	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(tmp, name), []byte(name+" v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	realGit(t, ctx, tmp, "add", "a.txt", "b.txt")
	realGit(t, ctx, tmp, "commit", "-m", "init")
	return tmp
}

// brSvc — Service на реальном git: NewGit(nil), опциональные BranchOps и
// CopyLocks.
func brSvc(t *testing.T, sessions Sessions, runs Runs, turns ActiveTurns, ops BranchOps, locks CopyLocks) *Service {
	t.Helper()
	s := New(NewGit(nil), sessions, runs, turns, time.Now).WithBranchOps(ops)
	if locks != nil {
		s = s.WithCopyLocks(locks)
	}
	return s
}

// brRefusal — ошибка обязана быть *Refusal; возвращает её для проверок полей.
func brRefusal(t *testing.T, err error) *Refusal {
	t.Helper()
	if err == nil {
		t.Fatal("ожидался отказ, получено nil")
	}
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("ошибка %v не является *Refusal", err)
	}
	return ref
}

// brBranches — имена локальных веток каталога dir.
func brBranches(t *testing.T, ctx context.Context, dir string) []string {
	t.Helper()
	list, err := NewGit(nil).LocalBranches(ctx, dir)
	if err != nil {
		t.Fatalf("local branches: %v", err)
	}
	names := make([]string, 0, len(list))
	for _, b := range list {
		names = append(names, b.Name)
	}
	return names
}

// brHasBranch — есть ли локальная ветка name.
func brHasBranch(t *testing.T, ctx context.Context, dir, name string) bool {
	t.Helper()
	for _, n := range brBranches(t, ctx, dir) {
		if n == name {
			return true
		}
	}
	return false
}

// brHead — текущая ветка каталога dir.
func brHead(t *testing.T, ctx context.Context, dir string) string {
	t.Helper()
	st, err := NewGit(nil).HeadState(ctx, dir)
	if err != nil {
		t.Fatalf("head state: %v", err)
	}
	return st.Branch
}

// brSha — полный SHA ревизии rev в каталоге dir.
func brSha(t *testing.T, ctx context.Context, dir, rev string) string {
	t.Helper()
	res, err := gitx.Run(ctx, dir, nil, nil, "rev-parse", "--verify", rev+"^{commit}")
	if err != nil {
		t.Fatalf("rev-parse %s: %v", rev, err)
	}
	return strings.TrimSpace(string(res.Stdout))
}

// brReadFile — содержимое файла path; тест падает при любой ошибке чтения.
func brReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Базовые действия ветвления без BranchOps возвращают ошибку.
func TestBranchWithoutOps(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	svc := New(NewGit(nil), &fakeSessions{}, &fakeRuns{}, fakeTurns{}, time.Now)
	if err := svc.Switch(ctx, tmp, "main"); err == nil {
		t.Error("Switch без BranchOps обязан вернуть ошибку")
	}
	if err := svc.CreateBranch(ctx, tmp, "x"); err == nil {
		t.Error("CreateBranch без BranchOps обязан вернуть ошибку")
	}
}

// Чистое переключение main->dev: untracked-файл остаётся на месте.
func TestBranchSwitchClean(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	realGit(t, ctx, tmp, "branch", "dev")
	if err := os.WriteFile(filepath.Join(tmp, "u.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	if err := svc.Switch(ctx, tmp, "dev"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	if got := brHead(t, ctx, tmp); got != "dev" {
		t.Errorf("head = %q, want dev", got)
	}
	if got := brReadFile(t, filepath.Join(tmp, "u.txt")); got != "keep\n" {
		t.Errorf("untracked file = %q, want %q", got, "keep\n")
	}
}

// Переключение на текущую ветку — no-op без обращения к git.
func TestBranchSwitchCurrentNoop(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	if err := svc.Switch(ctx, tmp, "main"); err != nil {
		t.Fatalf("switch to current: %v", err)
	}
	if got := brHead(t, ctx, tmp); got != "main" {
		t.Errorf("head = %q, want main", got)
	}
}

// Два изменённых отслеживаемых файла — отказ tracked_changes Count 2;
// переключения нет, файлы не тронуты.
func TestBranchSwitchTrackedChanges(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	realGit(t, ctx, tmp, "branch", "dev")
	if err := os.WriteFile(filepath.Join(tmp, "a.txt"), []byte("a v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "b.txt"), []byte("b v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	ref := brRefusal(t, svc.Switch(ctx, tmp, "dev"))
	if ref.Kind != "tracked_changes" {
		t.Errorf("kind = %q, want tracked_changes", ref.Kind)
	}
	if ref.Count != 2 {
		t.Errorf("count = %d, want 2", ref.Count)
	}
	if got := brHead(t, ctx, tmp); got != "main" {
		t.Errorf("head = %q, want main", got)
	}
	if got := brReadFile(t, filepath.Join(tmp, "a.txt")); got != "a v2\n" {
		t.Errorf("a.txt = %q, want %q", got, "a v2\n")
	}
	if got := brReadFile(t, filepath.Join(tmp, "b.txt")); got != "b v2\n" {
		t.Errorf("b.txt = %q, want %q", got, "b v2\n")
	}
}

// Занятость текущей копии: активный ход — busy By "turn"; прогон running с
// ID 5 — busy By "run" RunID 5.
func TestBranchSwitchBusy(t *testing.T) {
	ctx := context.Background()

	t.Run("turn", func(t *testing.T) {
		tmp := brRepo(t)
		realGit(t, ctx, tmp, "branch", "dev")
		sessions := &fakeSessions{list: []Session{{ID: "s1", Repo: evalp(t, tmp)}}}
		svc := brSvc(t, sessions, &fakeRuns{}, fakeTurns{active: []string{"s1"}}, NewBranchOps(nil), nil)
		ref := brRefusal(t, svc.Switch(ctx, tmp, "dev"))
		if ref.Kind != "busy" || ref.By != "turn" || ref.RunID != 0 {
			t.Errorf("refusal = %+v, want busy/turn/0", ref)
		}
		if got := brHead(t, ctx, tmp); got != "main" {
			t.Errorf("head = %q, want main", got)
		}
	})

	t.Run("run", func(t *testing.T) {
		tmp := brRepo(t)
		realGit(t, ctx, tmp, "branch", "dev")
		sessions := &fakeSessions{list: []Session{{ID: "s1", Repo: evalp(t, tmp)}}}
		runs := &fakeRuns{list: []Run{{ID: 5, SessionID: "s1", State: "running"}}}
		svc := brSvc(t, sessions, runs, fakeTurns{}, NewBranchOps(nil), nil)
		ref := brRefusal(t, svc.Switch(ctx, tmp, "dev"))
		if ref.Kind != "busy" || ref.By != "run" || ref.RunID != 5 {
			t.Errorf("refusal = %+v, want busy/run/5", ref)
		}
		if got := brHead(t, ctx, tmp); got != "main" {
			t.Errorf("head = %q, want main", got)
		}
	})
}

// Ветка, занятая связанной рабочей копией — branch_in_other_worktree с путём
// копии; после удаления каталога копии Missing становится true.
func TestBranchSwitchInOtherWorktree(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	wt := filepath.Join(tmp, "wt")
	realGit(t, ctx, tmp, "worktree", "add", wt, "-b", "w")

	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	ref := brRefusal(t, svc.Switch(ctx, tmp, "w"))
	if ref.Kind != "branch_in_other_worktree" {
		t.Errorf("kind = %q, want branch_in_other_worktree", ref.Kind)
	}
	if ref.Path != evalp(t, wt) {
		t.Errorf("path = %q, want %q", ref.Path, evalp(t, wt))
	}
	if ref.Missing {
		t.Error("missing must be false while the worktree directory exists")
	}
	if got := brHead(t, ctx, tmp); got != "main" {
		t.Errorf("head = %q, want main", got)
	}

	if err := os.RemoveAll(wt); err != nil {
		t.Fatal(err)
	}
	ref = brRefusal(t, svc.Switch(ctx, tmp, "w"))
	if ref.Kind != "branch_in_other_worktree" || !ref.Missing {
		t.Errorf("refusal = %+v, want branch_in_other_worktree with missing", ref)
	}
}

// Отсутствующая локальная ветка — branch_missing; ветка, удалённая локально,
// но существующая как origin/<name>, тоже branch_missing и не создаётся.
func TestBranchSwitchMissingBranch(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	realGit(t, ctx, tmp, "branch", "dev")
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)

	ref := brRefusal(t, svc.Switch(ctx, tmp, "nope"))
	if ref.Kind != "branch_missing" {
		t.Errorf("kind = %q, want branch_missing", ref.Kind)
	}

	// Локальная ветка удалена, remote-tracking ref origin/dev остался.
	sha := brSha(t, ctx, tmp, "dev")
	realGit(t, ctx, tmp, "update-ref", "refs/remotes/origin/dev", sha)
	realGit(t, ctx, tmp, "branch", "-D", "dev")
	ref = brRefusal(t, svc.Switch(ctx, tmp, "dev"))
	if ref.Kind != "branch_missing" {
		t.Errorf("kind = %q, want branch_missing", ref.Kind)
	}
	if brHasBranch(t, ctx, tmp, "dev") {
		t.Error("branch dev must not be created")
	}
	if got := brHead(t, ctx, tmp); got != "main" {
		t.Errorf("head = %q, want main", got)
	}
}

// Игнорируемый локально .fibe/profiles.yaml при отслеживаемом на ветке c с
// другим содержимым — git_failed со stderr; файл и ветка не тронуты.
func TestBranchSwitchIgnoredTracked(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)

	// Ветка c отслеживает .fibe/profiles.yaml с содержимым «branch».
	realGit(t, ctx, tmp, "switch", "-c", "c")
	if err := os.MkdirAll(filepath.Join(tmp, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	profiles := filepath.Join(tmp, ".fibe", "profiles.yaml")
	if err := os.WriteFile(profiles, []byte("branch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, ctx, tmp, "add", ".fibe/profiles.yaml")
	realGit(t, ctx, tmp, "commit", "-m", "profiles")
	realGit(t, ctx, tmp, "switch", "main")

	// Локально файл игнорируется и содержит другое содержимое.
	exclude := filepath.Join(tmp, ".git", "info", "exclude")
	if err := os.WriteFile(exclude, []byte(".fibe/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profiles, []byte("local\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
	ref := brRefusal(t, svc.Switch(ctx, tmp, "c"))
	if ref.Kind != "git_failed" {
		t.Errorf("kind = %q, want git_failed", ref.Kind)
	}
	if strings.TrimSpace(ref.GitStderr) == "" {
		t.Error("git stderr must be non-empty")
	}
	if got := brReadFile(t, profiles); got != "local\n" {
		t.Errorf("profiles.yaml = %q, want %q", got, "local\n")
	}
	if got := brHead(t, ctx, tmp); got != "main" {
		t.Errorf("head = %q, want main", got)
	}
}

// Создание ветки: feature/payment от текущего HEAD и переход на неё;
// существующее имя — branch_exists; плохие имена — invalid_branch_name без
// создания ветки.
func TestBranchCreateBranch(t *testing.T) {
	ctx := context.Background()

	t.Run("ok", func(t *testing.T) {
		tmp := brRepo(t)
		shaBefore := brSha(t, ctx, tmp, "HEAD")
		svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
		if err := svc.CreateBranch(ctx, tmp, "feature/payment"); err != nil {
			t.Fatalf("create branch: %v", err)
		}
		if got := brHead(t, ctx, tmp); got != "feature/payment" {
			t.Errorf("head = %q, want feature/payment", got)
		}
		if got := brSha(t, ctx, tmp, "feature/payment"); got != shaBefore {
			t.Errorf("branch sha = %q, want %q", got, shaBefore)
		}
	})

	t.Run("exists", func(t *testing.T) {
		tmp := brRepo(t)
		realGit(t, ctx, tmp, "branch", "feature/payment")
		svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
		ref := brRefusal(t, svc.CreateBranch(ctx, tmp, "feature/payment"))
		if ref.Kind != "branch_exists" {
			t.Errorf("kind = %q, want branch_exists", ref.Kind)
		}
		if got := brHead(t, ctx, tmp); got != "main" {
			t.Errorf("head = %q, want main", got)
		}
	})

	t.Run("invalid_names", func(t *testing.T) {
		tmp := brRepo(t)
		svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, NewBranchOps(nil), nil)
		for _, name := range []string{"-x", "@", "a..b"} {
			ref := brRefusal(t, svc.CreateBranch(ctx, tmp, name))
			if ref.Kind != "invalid_branch_name" {
				t.Errorf("name %q: kind = %q, want invalid_branch_name", name, ref.Kind)
			}
			if brHasBranch(t, ctx, tmp, name) {
				t.Errorf("name %q: branch must not be created", name)
			}
			if got := brHead(t, ctx, tmp); got != "main" {
				t.Errorf("name %q: head = %q, want main", name, got)
			}
		}
	})
}

// lockSpy — CopyLocks, записывающий вызовы LockCopy/unlock и корень захвата.
type lockSpy struct {
	mu     sync.Mutex
	events []string
	root   string
}

func (l *lockSpy) record(ev string) {
	l.mu.Lock()
	l.events = append(l.events, ev)
	l.mu.Unlock()
}

func (l *lockSpy) LockCopy(ctx context.Context, root string) (func(), error) {
	l.mu.Lock()
	l.root = root
	l.events = append(l.events, "lock")
	l.mu.Unlock()
	return func() { l.record("unlock") }, nil
}

func (l *lockSpy) snapshot() (events []string, root string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...), l.root
}

// spyOps — BranchOps, помечающий вызов SwitchBranch в журнал lockSpy.
type spyOps struct {
	inner BranchOps
	spy   *lockSpy
}

func (o *spyOps) CheckBranchName(ctx context.Context, dir, name string) error {
	return o.inner.CheckBranchName(ctx, dir, name)
}

func (o *spyOps) SwitchBranch(ctx context.Context, dir, name string) error {
	o.spy.record("git")
	return o.inner.SwitchBranch(ctx, dir, name)
}

func (o *spyOps) CreateBranch(ctx context.Context, dir, name string) error {
	return o.inner.CreateBranch(ctx, dir, name)
}

// Захват LockCopy происходит с нормализованным корнем до вызова git,
// unlock — после него.
func TestBranchLockOrder(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	realGit(t, ctx, tmp, "branch", "dev")
	spy := &lockSpy{}
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{},
		&spyOps{inner: NewBranchOps(nil), spy: spy}, spy)
	if err := svc.Switch(ctx, tmp, "dev"); err != nil {
		t.Fatalf("switch: %v", err)
	}
	events, root := spy.snapshot()
	if got, want := strings.Join(events, ","), "lock,git,unlock"; got != want {
		t.Errorf("events = %q, want %q", got, want)
	}
	if root != evalp(t, tmp) {
		t.Errorf("lock root = %q, want %q", root, evalp(t, tmp))
	}
	if got := brHead(t, ctx, tmp); got != "dev" {
		t.Errorf("head = %q, want dev", got)
	}
}

// realMutexLocks — CopyLocks поверх настоящих мьютексов по нормализованному
// корню: второй LockCopy того же корня ждёт unlock первого.
type realMutexLocks struct {
	mu  sync.Mutex
	per map[string]*sync.Mutex
}

func (l *realMutexLocks) LockCopy(ctx context.Context, root string) (func(), error) {
	l.mu.Lock()
	m, ok := l.per[root]
	if !ok {
		m = &sync.Mutex{}
		l.per[root] = m
	}
	// Реестр отпускаем до ожидания замка корня, иначе второй вызов висит навсегда.
	l.mu.Unlock()
	m.Lock()
	return func() { m.Unlock() }, nil
}

// blockOps — BranchOps, у которого SwitchBranch блокируется до закрытия
// канала release; сигнал в started означает вход в git-вызов.
type blockOps struct {
	inner   BranchOps
	started chan struct{}
	release chan struct{}
}

func (o *blockOps) CheckBranchName(ctx context.Context, dir, name string) error {
	return o.inner.CheckBranchName(ctx, dir, name)
}

func (o *blockOps) SwitchBranch(ctx context.Context, dir, name string) error {
	close(o.started)
	<-o.release
	return o.inner.SwitchBranch(ctx, dir, name)
}

func (o *blockOps) CreateBranch(ctx context.Context, dir, name string) error {
	return o.inner.CreateBranch(ctx, dir, name)
}

// Блокирующий git-вызов держит LockCopy: конкурентный LockCopy того же корня
// ждёт освобождения замка до возврата SwitchBranch.
func TestBranchLockHoldsDuringGit(t *testing.T) {
	ctx := context.Background()
	tmp := brRepo(t)
	realGit(t, ctx, tmp, "branch", "dev")
	locks := &realMutexLocks{per: map[string]*sync.Mutex{}}
	ops := &blockOps{
		inner:   NewBranchOps(nil),
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	svc := brSvc(t, &fakeSessions{}, &fakeRuns{}, fakeTurns{}, ops, locks)

	svcDone := make(chan error, 1)
	go func() { svcDone <- svc.Switch(ctx, tmp, "dev") }()

	// Ждём входа в SwitchBranch: захват корня уже должен случиться.
	<-ops.started

	lockDone := make(chan struct{})
	go func() {
		_, err := locks.LockCopy(ctx, evalp(t, tmp))
		if err != nil {
			t.Errorf("second lock copy: %v", err)
		}
		close(lockDone)
	}()
	select {
	case <-lockDone:
		t.Fatal("second LockCopy must wait while SwitchBranch runs")
	case <-time.After(300 * time.Millisecond):
	}

	close(ops.release)
	if err := <-svcDone; err != nil {
		t.Fatalf("switch: %v", err)
	}
	select {
	case <-lockDone:
	case <-time.After(5 * time.Second):
		t.Fatal("second LockCopy must proceed after unlock")
	}
}
