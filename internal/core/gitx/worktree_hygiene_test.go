package gitx

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const hygienePatch = "diff --git a/calc.go b/calc.go\n--- a/calc.go\n+++ b/calc.go\n@@ -1,3 +1,3 @@\n package demo\n \n-func Add(a, b int) int { return a - b }\n+func Add(a, b int) int { return a + b }\n"

// Регистрация рабочей копии осталась от убитого процесса (Cleanup не вызывался):
// создание копии с тем же именем проходит и при существующем, и при удалённом каталоге.
func TestCreateWorkspaceSurvivesStaleRegistration(t *testing.T) {
	for _, removeDir := range []bool{false, true} {
		name := "каталог на месте"
		if removeDir {
			name = "каталог удалён"
		}
		t.Run(name, func(t *testing.T) {
			repo := initTestRepo(t)
			ctx := context.Background()
			base := runGit(t, repo.Root, "rev-parse", "HEAD")

			stale, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "st", Name: "judge", BaseCommit: base})
			if err != nil {
				t.Fatalf("первая рабочая копия: %v", err)
			}
			writeTestFile(t, filepath.Join(stale.Path, "leftover.txt"), "остаток убитого процесса\n")
			if removeDir {
				if err := os.RemoveAll(stale.Path); err != nil {
					t.Fatal(err)
				}
			}

			// Новый коммит: повторная копия должна оказаться на запрошенном коммите, а не на прежнем.
			writeTestFile(t, filepath.Join(repo.Root, "next.go"), "package demo\n\nconst Next = 1\n")
			runGit(t, repo.Root, "add", "-A")
			runGit(t, repo.Root, "commit", "-qm", "next")
			next := runGit(t, repo.Root, "rev-parse", "HEAD")

			ws, err := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "st", Name: "judge", BaseCommit: next})
			if err != nil {
				t.Fatalf("оставшаяся регистрация не должна мешать созданию рабочей копии: %v", err)
			}
			defer func() { _ = ws.Cleanup(context.Background()) }()
			if got := runGit(t, ws.Path, "rev-parse", "HEAD"); got != next {
				t.Fatalf("рабочая копия на коммите %s, ожидали %s", got, next)
			}
			if _, statErr := os.Stat(filepath.Join(ws.Path, "next.go")); statErr != nil {
				t.Fatalf("в новой рабочей копии нет файла запрошенного коммита: %v", statErr)
			}
			if _, statErr := os.Stat(filepath.Join(ws.Path, "leftover.txt")); statErr == nil {
				t.Fatalf("новая рабочая копия не должна содержать файлов прежней")
			}
		})
	}
}

// Оставшаяся регистрация служебных рабочих копий <task>-frozenbase и <task>-result
// не мешает подготовке frozenBase и сборке результирующей ветки.
func TestFrozenBaseAndResultBranchSurviveStaleRegistration(t *testing.T) {
	repo := initTestRepo(t)
	ctx := context.Background()
	base := runGit(t, repo.Root, "rev-parse", "HEAD")
	for _, name := range []string{"hy-frozenbase", "hy-result"} {
		runGit(t, repo.Root, "worktree", "add", "-q", "--detach", filepath.Join(repo.Root, ".fibe", "wt", name), base)
	}

	writeTestFile(t, filepath.Join(repo.Root, "calc_test.go"), "package demo\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) { if Add(2, 3) != 5 { t.Fatal(\"bad\") } }\n")
	baseSHA, frozenSHA, err := repo.PrepareFrozenBase(ctx, "hy", "HEAD", []string{"calc_test.go"})
	if err != nil {
		t.Fatalf("PrepareFrozenBase при оставшейся регистрации: %v", err)
	}
	if baseSHA != base || frozenSHA == baseSHA {
		t.Fatalf("ожидали синтетический frozenSHA поверх базы, получили base=%s frozen=%s", baseSHA, frozenSHA)
	}

	branch, commits, err := repo.CreateResultBranch(ctx, ResultBranchOptions{
		TaskID:      "hy",
		BaseCommit:  baseSHA,
		FrozenBase:  frozenSHA,
		WinnerPatch: hygienePatch,
	})
	if err != nil {
		t.Fatalf("CreateResultBranch при оставшейся регистрации: %v", err)
	}
	if branch != "fibe/hy" || commits != 1 {
		t.Fatalf("ожидали ветку fibe/hy из одного коммита, получили %s (%d)", branch, commits)
	}
	if got := runGit(t, repo.Root, "show", "fibe/hy:calc.go"); !strings.Contains(got, "a + b") {
		t.Fatalf("в ветке нет патча победителя:\n%s", got)
	}
}

// Команды git worktree одного Repo не выполняются одновременно: параллельные создания и удаления
// рабочих копий проходят без ошибок и без пересечений. git подменён обёрткой, которая
// вызывает настоящий git и фиксирует пересечение любых двух команд worktree.
func TestWorktreeCommandsDoNotOverlap(t *testing.T) {
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	repo := initTestRepo(t)
	base := runGit(t, repo.Root, "rev-parse", "HEAD")

	binDir := t.TempDir()
	lockDir := filepath.Join(binDir, "lock")
	overlapLog := filepath.Join(binDir, "overlap.log")
	callsLog := filepath.Join(binDir, "calls.log")
	wrapper := fmt.Sprintf(`#!/bin/sh
case " $* " in
*" worktree "*)
	echo "$*" >> %q
	if ! mkdir %q 2>/dev/null; then
		echo "$*" >> %q
	fi
	sleep 0.1
	%q "$@"
	rc=$?
	rmdir %q 2>/dev/null
	exit $rc
	;;
esac
exec %q "$@"
`, callsLog, lockDir, overlapLog, realGit, lockDir, realGit)
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx := context.Background()
	var mu sync.Mutex
	var errs []error
	fail := func(err error) {
		mu.Lock()
		errs = append(errs, err)
		mu.Unlock()
	}
	create := func(wg *sync.WaitGroup, out []*Workspace, i int) {
		defer wg.Done()
		ws, cErr := repo.CreateWorkspace(ctx, WorkspaceOptions{TaskID: "par", Name: fmt.Sprintf("c%d", i+1), BaseCommit: base})
		if cErr != nil {
			fail(fmt.Errorf("создание c%d: %w", i+1, cErr))
			return
		}
		out[i] = ws
	}

	// 1. Четыре кандидата одновременно запрашивают рабочие копии.
	workspaces := make([]*Workspace, 6)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go create(&wg, workspaces, i)
	}
	wg.Wait()

	// 2. Две копии удаляются, пока создаются две новые.
	for i := 0; i < 2; i++ {
		if workspaces[i] == nil {
			continue
		}
		wg.Add(1)
		go func(ws *Workspace) {
			defer wg.Done()
			if cErr := ws.Cleanup(ctx); cErr != nil {
				fail(fmt.Errorf("удаление %s: %w", ws.Path, cErr))
			}
		}(workspaces[i])
	}
	for i := 4; i < 6; i++ {
		wg.Add(1)
		go create(&wg, workspaces, i)
	}
	wg.Wait()

	for i := 2; i < 6; i++ {
		if workspaces[i] == nil {
			continue
		}
		if _, statErr := os.Stat(filepath.Join(workspaces[i].Path, "calc.go")); statErr != nil {
			fail(fmt.Errorf("рабочая копия c%d неполна: %w", i+1, statErr))
		}
		_ = workspaces[i].Cleanup(ctx)
	}

	if len(errs) > 0 {
		t.Fatalf("параллельные операции с рабочими копиями должны проходить без ошибок: %v", errs)
	}
	calls, err := os.ReadFile(callsLog)
	if err != nil || strings.Count(string(calls), "\n") < 6 {
		t.Fatalf("обёртка git не увидела команд worktree (тест ничего не проверил): err=%v calls=%q", err, string(calls))
	}
	if data, readErr := os.ReadFile(overlapLog); readErr == nil && len(data) > 0 {
		t.Fatalf("команды git worktree выполнялись одновременно:\n%s", string(data))
	}
}
