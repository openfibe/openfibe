package gitx

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// setupMainPlusWorktrees создаёт основной репозиторий с коммитом на main и два
// связанных worktree: «wt one» с новой веткой w1 и «wt2» в detached HEAD.
func setupMainPlusWorktrees(t *testing.T) (repo *Repo, mainDir, wtOne, wt2 string) {
	t.Helper()
	repo = initTestRepo(t)
	mainDir = repo.Root
	tmp := t.TempDir()
	wtOne = filepath.Join(tmp, "wt one")
	wt2 = filepath.Join(tmp, "wt2")
	runGit(t, mainDir, "worktree", "add", "-q", "-b", "w1", wtOne)
	runGit(t, mainDir, "worktree", "add", "-q", "--detach", wt2)
	return repo, mainDir, wtOne, wt2
}

// mustEvalPath возвращает EvalSymlinks пути: на macOS каталоги t.TempDir лежат
// под /var, который сам является ссылкой.
func mustEvalPath(t *testing.T, path string) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("eval symlinks %s: %v", path, err)
	}
	return p
}

// findWorktreeEntry ищет запись по суффиксу пути (путь может быть уже удалён).
func findWorktreeEntry(t *testing.T, entries []WorktreeEntry, suffix string) WorktreeEntry {
	t.Helper()
	for _, e := range entries {
		if strings.HasSuffix(e.Path, suffix) {
			return e
		}
	}
	t.Fatalf("в списке worktree нет пути с суффиксом %q: %+v", suffix, entries)
	return WorktreeEntry{}
}

func TestLocalBranchesList(t *testing.T) {
	repo := initTestRepo(t)
	runGit(t, repo.Root, "branch", "feature/x")
	runGit(t, repo.Root, "branch", "b")

	ctx := context.Background()
	branches, err := repo.LocalBranches(ctx)
	if err != nil {
		t.Fatalf("LocalBranches: %v", err)
	}
	if len(branches) != 3 {
		t.Fatalf("ожидали 3 ветки, получили %d: %+v", len(branches), branches)
	}
	wantNames := []string{"b", "feature/x", "main"}
	for i, want := range wantNames {
		if branches[i].Name != want {
			t.Fatalf("ветка %d: ожидали %q, получили %q (сортировка сломана): %+v", i, want, branches[i].Name, branches)
		}
		wantSHA := runGit(t, repo.Root, "rev-parse", want)
		if branches[i].SHA != wantSHA {
			t.Fatalf("SHA ветки %q: ожидали %s, получили %s", want, wantSHA, branches[i].SHA)
		}
		if len(branches[i].SHA) != 40 && len(branches[i].SHA) != 64 {
			t.Fatalf("SHA ветки %q не полный commit id: %q", want, branches[i].SHA)
		}
	}
}

func TestWorktreesList(t *testing.T) {
	repo, mainDir, wtOne, wt2 := setupMainPlusWorktrees(t)
	ctx := context.Background()

	entries, err := repo.Worktrees(ctx)
	if err != nil {
		t.Fatalf("Worktrees: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("ожидали 3 worktree, получили %d: %+v", len(entries), entries)
	}

	// Первый — основной: Main:true, ветка main.
	first := entries[0]
	if !first.Main {
		t.Fatalf("первая запись должна быть Main:true: %+v", first)
	}
	if first.Branch != "main" {
		t.Fatalf("у основной записи Branch: ожидали %q, получили %q", "main", first.Branch)
	}
	if first.Path != mustEvalPath(t, mainDir) {
		t.Fatalf("путь основной записи: ожидали %q, получили %q", mustEvalPath(t, mainDir), first.Path)
	}
	if first.Detached || first.Bare || first.Locked || first.Prunable {
		t.Fatalf("неожиданные флаги основной записи: %+v", first)
	}
	for _, e := range entries[1:] {
		if e.Main {
			t.Fatalf("Main:true только у первой записи: %+v", e)
		}
	}

	// Второй — «wt one» (пробел в имени сохраняется), ветка w1.
	one := findWorktreeEntry(t, entries[1:], "wt one")
	if !strings.HasSuffix(one.Path, "wt one") {
		t.Fatalf("путь второго worktree должен кончаться на %q: %q", "wt one", one.Path)
	}
	if got := mustEvalPath(t, wtOne); one.Path != got {
		t.Fatalf("путь worktree %q: ожидали %q, получили %q", "wt one", got, one.Path)
	}
	if one.Branch != "w1" {
		t.Fatalf("Branch второго worktree: ожидали %q, получили %q", "w1", one.Branch)
	}
	if one.Detached || one.Bare || one.Locked || one.Prunable {
		t.Fatalf("неожиданные флаги worktree %q: %+v", "wt one", one)
	}
	if one.HEAD == "" {
		t.Fatalf("HEAD второго worktree пуст: %+v", one)
	}

	// Третий — detached, HEAD заполнен, ветки нет.
	second := findWorktreeEntry(t, entries[1:], "wt2")
	if !second.Detached {
		t.Fatalf("третий worktree должен быть Detached: %+v", second)
	}
	if second.Branch != "" {
		t.Fatalf("Branch detached worktree: ожидали пустую строку, получили %q", second.Branch)
	}
	if second.HEAD == "" {
		t.Fatalf("HEAD detached worktree пуст: %+v", second)
	}
	if got := mustEvalPath(t, wt2); second.Path != got {
		t.Fatalf("путь worktree %q: ожидали %q, получили %q", "wt2", got, second.Path)
	}
}

func TestWorktreesLocked(t *testing.T) {
	repo, _, _, wt2 := setupMainPlusWorktrees(t)
	runGit(t, repo.Root, "worktree", "lock", "--reason", "keep me", wt2)
	ctx := context.Background()

	entries, err := repo.Worktrees(ctx)
	if err != nil {
		t.Fatalf("Worktrees: %v", err)
	}
	locked := findWorktreeEntry(t, entries, "wt2")
	if !locked.Locked {
		t.Fatalf("worktree %q должен быть Locked: %+v", "wt2", locked)
	}
	if locked.LockReason != "keep me" {
		t.Fatalf("LockReason: ожидали %q, получили %q", "keep me", locked.LockReason)
	}
	// Несвязанный worktree остаётся незаблокирован.
	one := findWorktreeEntry(t, entries, "wt one")
	if one.Locked {
		t.Fatalf("worktree %q не должен быть Locked: %+v", "wt one", one)
	}
}

func TestWorktreesPrunable(t *testing.T) {
	repo, _, wtOne, _ := setupMainPlusWorktrees(t)
	if err := os.RemoveAll(wtOne); err != nil {
		t.Fatalf("удалить каталог worktree: %v", err)
	}
	ctx := context.Background()

	entries, err := repo.Worktrees(ctx)
	if err != nil {
		t.Fatalf("Worktrees: %v", err)
	}
	pruned := findWorktreeEntry(t, entries, "wt one")
	if !pruned.Prunable {
		t.Fatalf("worktree с удалённым каталогом должен быть Prunable: %+v", entries)
	}
	if pruned.PrunableReason == "" {
		t.Fatalf("у Prunable worktree пуста причина: %+v", pruned)
	}
}

func TestLocation(t *testing.T) {
	_, mainDir, wtOne, _ := setupMainPlusWorktrees(t)
	ctx := context.Background()
	wantMain := mustEvalPath(t, mainDir)

	// Из основного репозитория: Linked:false, MainPath — корень.
	locMain, err := NewRepo(mainDir).Location(ctx)
	if err != nil {
		t.Fatalf("Location из основного репозитория: %v", err)
	}
	if locMain.Linked {
		t.Fatalf("основной репозиторий не должен быть Linked: %+v", locMain)
	}
	if locMain.MainPath != wantMain {
		t.Fatalf("MainPath основного: ожидали %q, получили %q", wantMain, locMain.MainPath)
	}

	// Из связанного worktree «wt one»: Linked:true, тот же MainPath.
	locOne, err := NewRepo(wtOne).Location(ctx)
	if err != nil {
		t.Fatalf("Location из worktree %q: %v", "wt one", err)
	}
	if !locOne.Linked {
		t.Fatalf("связанный worktree должен быть Linked: %+v", locOne)
	}
	if locOne.MainPath != wantMain {
		t.Fatalf("MainPath из %q: ожидали %q, получили %q", "wt one", wantMain, locOne.MainPath)
	}
	if locOne.GitDir == locOne.CommonDir {
		t.Fatalf("GitDir и CommonDir совпадают у связанного worktree: %+v", locOne)
	}
	if locOne.GitDir == "" || locOne.CommonDir == "" {
		t.Fatalf("пустые GitDir/CommonDir: %+v", locOne)
	}

	// Из ссылки на «wt one»: Linked:true, тот же MainPath.
	linkPath := filepath.Join(t.TempDir(), "wt-one-link")
	if err := os.Symlink(wtOne, linkPath); err != nil {
		t.Skipf("не удалось создать ссылку: %v", err)
	}
	locLink, err := NewRepo(linkPath).Location(ctx)
	if err != nil {
		t.Fatalf("Location через ссылку на %q: %v", "wt one", err)
	}
	if !locLink.Linked {
		t.Fatalf("репозиторий через ссылку на worktree должен быть Linked: %+v", locLink)
	}
	if locLink.MainPath != wantMain {
		t.Fatalf("MainPath через ссылку: ожидали %q, получили %q", wantMain, locLink.MainPath)
	}
}

func TestParseWorktreeList(t *testing.T) {
	// Пустой ввод — пустой список без ошибки.
	entries, err := ParseWorktreeList(nil)
	if err != nil {
		t.Fatalf("ParseWorktreeList(nil): %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("ожидали пустой список, получили %+v", entries)
	}

	// Рукописный вывод: путь с переводом строки и пробелом, detached, locked
	// с причиной, неизвестный атрибут, bare, чужой префикс ref и последняя
	// запись без завершающего пустого поля.
	out := "worktree /tmp/a\nb\x00" +
		"HEAD 1111111111111111111111111111111111111111\x00" +
		"branch refs/heads/feature/x\x00\x00" +
		"worktree /tmp/c\x00" +
		"HEAD 2222222222222222222222222222222222222222\x00" +
		"detached\x00\x00" +
		"worktree /tmp/d\x00" +
		"locked keep me\x00\x00" +
		"worktree /tmp/e\x00" +
		"bogus attribute ignored\x00\x00" +
		"worktree /tmp/f\x00" +
		"bare\x00\x00" +
		"worktree /tmp/g\x00" +
		"branch refs/tags/v1\x00" +
		"worktree /tmp/h\x00" +
		"prunable gone" // запись без завершающего пустого поля
	entries, err = ParseWorktreeList([]byte(out))
	if err != nil {
		t.Fatalf("ParseWorktreeList: %v", err)
	}
	if len(entries) != 7 {
		t.Fatalf("ожидали 7 записей, получили %d: %+v", len(entries), entries)
	}

	e0 := entries[0]
	if !e0.Main {
		t.Fatalf("первая запись должна быть Main:true: %+v", e0)
	}
	if e0.Path != "/tmp/a\nb" {
		t.Fatalf("путь с переводом строки: ожидали %q, получили %q", "/tmp/a\nb", e0.Path)
	}
	if e0.HEAD != "1111111111111111111111111111111111111111" {
		t.Fatalf("HEAD первой записи: %q", e0.HEAD)
	}
	if e0.Branch != "feature/x" {
		t.Fatalf("Branch первой записи: ожидали %q, получили %q", "feature/x", e0.Branch)
	}
	if e0.Detached || e0.Bare || e0.Locked || e0.Prunable {
		t.Fatalf("неожиданные флаги первой записи: %+v", e0)
	}

	e1 := entries[1]
	if !e1.Detached || e1.HEAD != "2222222222222222222222222222222222222222" {
		t.Fatalf("detached запись: %+v", e1)
	}
	if e1.Main {
		t.Fatalf("не первая запись не должна быть Main: %+v", e1)
	}

	e2 := entries[2]
	if !e2.Locked || e2.LockReason != "keep me" {
		t.Fatalf("locked запись: ожидали Locked=true LockReason=%q, получили %+v", "keep me", e2)
	}

	e3 := entries[3]
	if e3.Path != "/tmp/e" || e3.HEAD != "" || e3.Branch != "" || e3.Locked || e3.Prunable {
		t.Fatalf("неизвестный атрибут должен игнорироваться: %+v", e3)
	}

	e4 := entries[4]
	if !e4.Bare || e4.Branch != "" {
		t.Fatalf("bare запись: %+v", e4)
	}

	e5 := entries[5]
	if e5.Branch != "refs/tags/v1" {
		t.Fatalf("чужой префикс ref сохраняется: ожидали %q, получили %q", "refs/tags/v1", e5.Branch)
	}
	if e5.Path != "/tmp/g" {
		t.Fatalf("путь записи /tmp/g: %q", e5.Path)
	}

	// Последняя запись без терминатора сбрасывается один раз, без дубля.
	e6 := entries[6]
	if !e6.Prunable || e6.PrunableReason != "gone" || e6.Path != "/tmp/h" {
		t.Fatalf("prunable запись: ожидали /tmp/h с Prunable=true причиной %q, получили %+v", "gone", e6)
	}

	bare, err := ParseWorktreeList([]byte("worktree /tmp/x\x00prunable"))
	if err != nil || len(bare) != 1 || !bare[0].Prunable || bare[0].PrunableReason != "" {
		t.Fatalf("голый prunable должен разбираться: %+v, %v", bare, err)
	}
}

func TestParseWorktreeListAttributeBeforeWorktree(t *testing.T) {
	_, err := ParseWorktreeList([]byte("HEAD 1111\x00"))
	if err == nil {
		t.Fatal("атрибут до поля worktree должен быть ошибкой")
	}
	if !strings.Contains(err.Error(), "before worktree field") {
		t.Fatalf("неожиданный текст ошибки: %v", err)
	}
}
