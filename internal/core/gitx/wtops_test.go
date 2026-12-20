package gitx

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// evalRoot раскрывает ссылки временного каталога (на macOS /var — ссылка).
func evalRoot(t *testing.T, dir string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve %s: %v", dir, err)
	}
	return p
}

// TestAddWorktreeBranchSuccess: новая связанная копия стоит на ветке from.
func TestAddWorktreeBranchSuccess(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepoShared(main, NewWorktreeLocks())
	ctx := context.Background()

	dir := filepath.Join(root, "wt1")
	if err := r.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree branch: %v", err)
	}
	if got := runGit(t, dir, "symbolic-ref", "--short", "HEAD"); got != "w1" {
		t.Errorf("branch in new worktree = %q, want %q", got, "w1")
	}
}

// TestAddWorktreeBranchErrors: непустой каталог и существующая ветка — *GitError
// с непустым Stderr; относительный каталог — ошибка без запуска git.
func TestAddWorktreeBranchErrors(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepo(main)
	ctx := context.Background()
	var gitErr *GitError

	// Непустой существующий каталог.
	occupied := filepath.Join(root, "occupied")
	writeTestFile(t, filepath.Join(occupied, "f.txt"), "x\n")
	err := r.AddWorktreeBranch(ctx, occupied, "w1", "main")
	if !errors.As(err, &gitErr) {
		t.Fatalf("add into occupied dir: error is not *GitError: %v", err)
	}
	if strings.TrimSpace(gitErr.Stderr) == "" {
		t.Error("git error for occupied dir has empty Stderr")
	}

	// Относительный каталог: ошибка до запуска git, копия не создаётся.
	if err := r.AddWorktreeBranch(ctx, "wtrel", "wrel", "main"); err == nil {
		t.Fatal("expected error for relative worktree directory")
	}
	if out := runGit(t, main, "worktree", "list"); strings.Contains(out, "wtrel") {
		t.Errorf("worktree created for relative dir: %s", out)
	}

	// Существующая ветка.
	dir := filepath.Join(root, "wt1")
	if err := r.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	err = r.AddWorktreeBranch(ctx, filepath.Join(root, "wt2"), "w1", "main")
	if !errors.As(err, &gitErr) {
		t.Fatalf("add with existing branch: error is not *GitError: %v", err)
	}
	if strings.TrimSpace(gitErr.Stderr) == "" {
		t.Error("git error for existing branch has empty Stderr")
	}
}

// TestRemoveWorktree: чистая копия снимается; с изменённым отслеживаемым файлом
// без force — ошибка с сохранением каталога и правки, с force — удаление.
func TestRemoveWorktree(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepo(main)
	ctx := context.Background()

	dir := filepath.Join(root, "wt1")
	if err := r.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	if err := r.RemoveWorktree(ctx, dir, false); err != nil {
		t.Fatalf("remove clean worktree: %v", err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree directory still exists after remove: %v", err)
	}
	if out := runGit(t, main, "worktree", "list"); strings.Contains(out, "wt1") {
		t.Errorf("worktree still registered after remove: %s", out)
	}

	// Изменённый отслеживаемый файл.
	dir2 := filepath.Join(root, "wt2")
	if err := r.AddWorktreeBranch(ctx, dir2, "w2", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	writeTestFile(t, filepath.Join(dir2, "f.txt"), "modified\n")
	var gitErr *GitError
	if err := r.RemoveWorktree(ctx, dir2, false); !errors.As(err, &gitErr) {
		t.Fatalf("remove dirty worktree without force: error is not *GitError: %v", err)
	}
	data, rErr := os.ReadFile(filepath.Join(dir2, "f.txt"))
	if rErr != nil || string(data) != "modified\n" {
		t.Errorf("modification lost after failed remove: %q, %v", string(data), rErr)
	}
	if err := r.RemoveWorktree(ctx, dir2, true); err != nil {
		t.Fatalf("remove dirty worktree with force: %v", err)
	}
	if _, err := os.Lstat(dir2); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree directory still exists after force remove: %v", err)
	}
}

// TestPruneDryRunAndPrune: три устаревшие регистрации видны в PruneDryRun,
// ничего не удаляется; без файла gitdir Path пуст; Prune их очищает.
func TestPruneDryRunAndPrune(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	r := NewRepo(main)
	ctx := context.Background()

	wtDirs := []string{
		filepath.Join(root, "wt1"),
		filepath.Join(root, "wt2"),
		filepath.Join(root, "wt3"),
	}
	for i, dir := range wtDirs {
		if err := r.AddWorktreeBranch(ctx, dir, "w"+string(rune('1'+i)), "main"); err != nil {
			t.Fatalf("add worktree %d: %v", i+1, err)
		}
	}
	wtRoot := filepath.Join(main, ".git", "worktrees")
	entries, err := os.ReadDir(wtRoot)
	if err != nil {
		t.Fatalf("read worktrees dir: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("worktrees dir has %d entries, want 3", len(entries))
	}
	ids := map[string]bool{}
	for _, e := range entries {
		ids[e.Name()] = true
	}

	// Две копии удалены с диска, у третьей удалён файл .git.
	if err := os.RemoveAll(wtDirs[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(wtDirs[1]); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(wtDirs[2], ".git")); err != nil {
		t.Fatal(err)
	}

	cands, err := r.PruneDryRun(ctx)
	if err != nil {
		t.Fatalf("prune dry run: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("dry run returned %d candidates, want 3: %+v", len(cands), cands)
	}
	byID := map[string]PruneCandidate{}
	for _, c := range cands {
		if !ids[c.ID] {
			t.Errorf("unexpected candidate ID %q", c.ID)
		}
		if c.Reason == "" {
			t.Errorf("candidate %q has empty reason", c.ID)
		}
		want := filepath.Join(root, c.ID)
		if c.Path != want {
			t.Errorf("candidate %q: Path = %q, want %q", c.ID, c.Path, want)
		}
		byID[c.ID] = c
	}
	// Ничего не удалено: записи registrations на месте.
	for _, id := range []string{"wt1", "wt2", "wt3"} {
		if _, err := os.Stat(filepath.Join(wtRoot, id)); err != nil {
			t.Errorf("registration %s removed by dry run: %v", id, err)
		}
	}
	for _, id := range []string{"wt1", "wt2"} {
		if !strings.Contains(byID[id].Reason, "non-existent") {
			t.Errorf("candidate %q: reason = %q, want non-existent location", id, byID[id].Reason)
		}
	}
	if !strings.Contains(byID["wt3"].Reason, "does not exist") {
		t.Errorf("candidate wt3: reason = %q, want missing gitdir", byID["wt3"].Reason)
	}

	// У третьей копии удаляем файл gitdir: git его по-прежнему репортит, Path пуст.
	if err := os.Remove(filepath.Join(wtRoot, "wt3", "gitdir")); err != nil {
		t.Fatal(err)
	}
	cands, err = r.PruneDryRun(ctx)
	if err != nil {
		t.Fatalf("prune dry run after gitdir removal: %v", err)
	}
	if len(cands) != 3 {
		t.Fatalf("dry run returned %d candidates, want 3: %+v", len(cands), cands)
	}
	for _, c := range cands {
		if c.ID == "wt3" && c.Path != "" {
			t.Errorf("candidate wt3: Path = %q, want empty", c.Path)
		}
		if c.ID != "wt3" && c.Path == "" {
			t.Errorf("candidate %q: unexpected empty Path", c.ID)
		}
	}

	// Prune очищает регистрации.
	if err := r.Prune(ctx); err != nil {
		t.Fatalf("prune: %v", err)
	}
	cands, err = r.PruneDryRun(ctx)
	if err != nil {
		t.Fatalf("prune dry run after prune: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("dry run after prune returned %d candidates: %+v", len(cands), cands)
	}
	entries, err = os.ReadDir(wtRoot)
	if err != nil {
		t.Fatalf("read worktrees dir: %v", err)
	}
	for _, e := range entries {
		if ids[e.Name()] {
			t.Errorf("registration %s still exists after prune", e.Name())
		}
	}
}

// TestPruneDryRunCleanRepo: чистый репозиторий — пустой срез без ошибки.
func TestPruneDryRunCleanRepo(t *testing.T) {
	main := initWtRepo(t)
	r := NewRepo(main)
	cands, err := r.PruneDryRun(context.Background())
	if err != nil {
		t.Fatalf("prune dry run: %v", err)
	}
	if len(cands) != 0 {
		t.Fatalf("clean repo: %d candidates, want 0: %+v", len(cands), cands)
	}
}

// TestRegisteredAt: основная копия — ok=false; связанная — время файла commondir,
// не меняющееся после чтения состояния и git status.
func TestRegisteredAt(t *testing.T) {
	main := initWtRepo(t)
	root := evalRoot(t, main)
	ctx := context.Background()

	mainR := NewRepo(main)
	ts, ok, err := mainR.RegisteredAt(ctx)
	if err != nil || ok || !ts.IsZero() {
		t.Fatalf("main worktree: got (%v, %v, %v), want (zero, false, nil)", ts, ok, err)
	}

	dir := filepath.Join(root, "wt1")
	if err := mainR.AddWorktreeBranch(ctx, dir, "w1", "main"); err != nil {
		t.Fatalf("add worktree: %v", err)
	}
	linked := NewRepoShared(dir, nil)
	first, ok, err := linked.RegisteredAt(ctx)
	if err != nil || !ok {
		t.Fatalf("linked worktree: got (%v, %v, %v), want (time, true, nil)", first, ok, err)
	}
	fi, err := os.Stat(filepath.Join(main, ".git", "worktrees", "wt1", "commondir"))
	if err != nil {
		t.Fatalf("stat commondir: %v", err)
	}
	if !first.Equal(fi.ModTime()) {
		t.Errorf("RegisteredAt = %v, want commondir mtime %v", first, fi.ModTime())
	}

	// Чтение состояния не должно менять время регистрации.
	if _, err := linked.HeadState(ctx); err != nil {
		t.Fatalf("head state: %v", err)
	}
	if _, err := linked.Worktrees(ctx); err != nil {
		t.Fatalf("worktrees: %v", err)
	}
	runGit(t, dir, "status", "--porcelain")
	second, ok, err := linked.RegisteredAt(ctx)
	if err != nil || !ok {
		t.Fatalf("linked worktree second call: got (%v, %v, %v)", second, ok, err)
	}
	if !second.Equal(first) {
		t.Errorf("RegisteredAt changed after reads: %v then %v", first, second)
	}
}

// TestPruneSerialized: Prune ждёт удерживаемый мьютекс реестра.
func TestPruneSerialized(t *testing.T) {
	main := initWtRepo(t)
	l := NewWorktreeLocks()
	a := NewRepoShared(main, l)
	ctx := context.Background()

	unlockA, err := a.LockWorktrees(ctx)
	if err != nil {
		t.Fatalf("lock a: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- NewRepoShared(main, l).Prune(ctx) }()

	select {
	case err := <-done:
		t.Fatalf("prune returned while the lock is held: %v", err)
	case <-time.After(250 * time.Millisecond):
		// Так и должно быть: prune ждёт unlock().
	}
	unlockA()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("prune: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("prune did not return after unlock")
	}
}

// TestParsePruneDryRunLine: разбор строки dry-run и unexpected line.
func TestParsePruneDryRunLine(t *testing.T) {
	c, err := parsePruneDryRunLine("Removing worktrees/wt1: gitdir file points to non-existent location")
	if err != nil {
		t.Fatalf("parse valid line: %v", err)
	}
	if c.ID != "wt1" {
		t.Errorf("ID = %q, want %q", c.ID, "wt1")
	}
	if c.Reason != "gitdir file points to non-existent location" {
		t.Errorf("Reason = %q", c.Reason)
	}
	bad := []string{
		"warning: something else",
		"Removing worktrees/wt1",
		"prune: nothing to do",
	}
	for _, line := range bad {
		if _, err := parsePruneDryRunLine(line); !errors.Is(err, ErrUnparsedPrune) {
			t.Errorf("line %q: err = %v, want ErrUnparsedPrune", line, err)
		}
	}
}
