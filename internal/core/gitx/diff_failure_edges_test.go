package gitx_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а diff-failure-edges (ревью 8f4f850): удалённый index,
// посторонняя жалоба на pack/, база объектов по ссылке, отмена во время проверки.

// Сценарий «index удалён».
func TestDiffRebuildsMissingIndex(t *testing.T) {
	type variant struct{ isolated, lock bool }
	for name, v := range map[string]variant{
		"связанная копия":              {},
		"связанная копия и index.lock": {lock: true},
		"снимок":              {isolated: true},
		"снимок и index.lock": {isolated: true, lock: true},
	} {
		t.Run(name, func(t *testing.T) {
			repo, root := xfRepo(t)
			wbWrite(t, filepath.Join(root, ".gitignore"), "*.gen\n")
			wbWrite(t, filepath.Join(root, "keep.gen"), "x\n")
			xfGit(t, root, "add", "-f", "keep.gen")
			wbCommitAll(t, root)
			ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{
				TaskID: "fe", Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: v.isolated,
			})
			if err != nil {
				t.Fatal(err)
			}
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			gitDir := dfGitDir(t, ws)
			drop := func() {
				t.Helper()
				if err := os.Remove(filepath.Join(gitDir, "index")); err != nil {
					t.Fatal(err)
				}
				if v.lock {
					wbWrite(t, filepath.Join(gitDir, "index.lock"), "")
				}
			}
			drop()
			wbWantOwnDiff(t, ws)
			if v.isolated {
				return
			}
			drop()
			changes, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
			if err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%+v", changes); strings.Contains(got, "keep.gen") {
				t.Fatalf("keep.gen в перечне изменений: %s", got)
			}
		})
	}
}

// Сценарий «Посторонняя жалоба на pack/»: git пишет о битом файле и при исправной работе.
func TestDiffPackComplaintIsNotMachineFailure(t *testing.T) {
	root, ws := wbSetup(t, false)
	objects := xfGit(t, root, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	midx := filepath.Join(objects, "pack", "multi-pack-index")
	wbWrite(t, midx, "мусор")
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	dfWantFailed(t, ws, "sub/")
	// Без жалобы в ответе git тест ничего не проверял бы.
	dfWantFailed(t, ws, midx)
}

// Сценарий «Большой файл при закрытом pack/»: такой файл git пишет сразу в pack/tmp_….
func TestDiffClosedPackDirIsMachineFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	root, ws := wbSetup(t, false)
	xfGit(t, root, "config", "core.bigFileThreshold", "1k")
	// С autocrlf=input git читает файл в память, и порог не действует.
	xfGit(t, root, "config", "core.autocrlf", "false")
	wbWrite(t, filepath.Join(ws.Path, "big.txt"), strings.Repeat("строка\n", 1000))
	objects := filepath.Join(root, ".git", "objects")
	pack := filepath.Join(objects, "pack")
	if err := os.Chmod(pack, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pack, 0o755) })
	deWantMachine(t, ws, filepath.Join("objects", "pack", "tmp_"), "repository cannot store git objects")
}

// Сценарий «База объектов — ссылка»: git называет путь через ссылку.
func TestDiffLinkedUserObjects(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	root, ws := wbSetup(t, false)
	objects := filepath.Join(root, ".git", "objects")
	store := filepath.Join(t.TempDir(), "store")
	if err := os.Rename(objects, store); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(store, objects); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(ws.Path, "a.txt")
	wbWrite(t, file, "a\nправка кандидата\n")
	shard := filepath.Join(store, xfGit(t, root, "hash-object", file)[:2])
	if err := os.MkdirAll(shard, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shard, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shard, 0o755) })
	deWantMachine(t, ws, filepath.Join(".git", "objects"), "repository cannot store git objects")
}

// Жалоба на pack/ рядом с настоящим отказом записи его не заслоняет.
func TestDiffPackComplaintKeepsMachineFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	root, ws := wbSetup(t, false)
	objects := xfGit(t, root, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	midx := filepath.Join(objects, "pack", "multi-pack-index")
	wbWrite(t, midx, "мусор")
	file := filepath.Join(ws.Path, "a.txt")
	wbWrite(t, file, "a\nправка кандидата\n")
	shard := filepath.Join(objects, xfGit(t, root, "hash-object", file)[:2])
	if err := os.MkdirAll(shard, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shard, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shard, 0o755) })
	deWantMachine(t, ws, midx, "repository cannot store git objects")
}

// Сценарий «Снимок при закрытой базе пользователя» после удачной пробы: каждая
// проба пишет новый объект, готовый git не переписывает.
func TestDiffSnapshotProbesAgain(t *testing.T) {
	root, ws := wbSetup(t, true)
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	dfWantFailed(t, ws, "sub/")
	dfCloseObjects(t, filepath.Join(root, ".git"))
	deWantMachine(t, ws, "sub/", "repository cannot store git objects")
}

// feGit подменяет git обёрткой: команда с аргументом $FE_ARG выполняет action.
func feGit(t *testing.T, arg, action string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"$FE_ARG\" ]; then " + action + "; fi\ndone\nexec \"$FE_GIT\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FE_ARG", arg)
	t.Setenv("FE_GIT", real)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Сценарий «Путь базы неизвестен».
func TestDiffUnknownUserObjectsPath(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
			feGit(t, "rev-parse", "echo 'fatal: сбой пути' >&2; exit 128")
			deWantMachine(t, ws, "sub/", "сбой пути", "repository cannot store git objects")
		})
	}
}

// Сценарий «Отмена во время проверки базы».
func TestDiffCancelDuringObjectsCheck(t *testing.T) {
	for _, arg := range []string{"rev-parse", "hash-object"} {
		t.Run(arg, func(t *testing.T) {
			_, ws := wbSetup(t, false)
			xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
			mark := filepath.Join(t.TempDir(), "mark")
			t.Setenv("FE_MARK", mark)
			feGit(t, arg, ": > \"$FE_MARK\"; exec sleep 30")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					if _, err := os.Stat(mark); err == nil {
						cancel()
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
			_, err := ws.Diff(ctx)
			if ctx.Err() == nil {
				t.Fatalf("проверка базы не запускалась: %v", err)
			}
			if err == nil || errors.Is(err, gitx.ErrDiffFailed) || !strings.Contains(err.Error(), "sub/") {
				t.Fatalf("ожидали прежнюю ошибку git add: %v", err)
			}
			if strings.Contains(err.Error(), "cannot store") {
				t.Fatalf("ложная причина: %v", err)
			}
		})
	}
}
