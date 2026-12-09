package gitx_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты круга fix1 change'а workspace-boundaries (ревью cf828fe):
// подмена .git у изолированного снимка, ссылки на месте копии, дифф от своего коммита.

func wbCommitAll(t *testing.T, dir string) {
	t.Helper()
	xfGit(t, dir, "add", "-A")
	xfGit(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "свой")
}

func wbSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// Сценарии «.git снимка — ссылка на репозиторий пользователя», «Новый репозиторий…».
func TestSnapshotForgedGitIsLost(t *testing.T) {
	for _, tc := range []struct {
		name  string
		forge func(t *testing.T, root string, ws *gitx.Workspace)
	}{
		{"ссылка на .git пользователя", func(t *testing.T, root string, ws *gitx.Workspace) {
			wbSymlink(t, filepath.Join(root, ".git"), filepath.Join(ws.Path, ".git"))
		}},
		{"файл gitdir на .git пользователя", func(t *testing.T, root string, ws *gitx.Workspace) {
			wbWrite(t, filepath.Join(ws.Path, ".git"), "gitdir: "+filepath.Join(root, ".git")+"\n")
		}},
		{"git init без коммита", func(t *testing.T, _ string, ws *gitx.Workspace) {
			xfGit(t, ws.Path, "init", "-q", "-b", "main")
		}},
		{"git init и коммит", func(t *testing.T, _ string, ws *gitx.Workspace) {
			xfGit(t, ws.Path, "init", "-q", "-b", "main")
			wbCommitAll(t, ws.Path)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, ws := wbSetup(t, true)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			wbDropGit(t, ws)
			tc.forge(t, root, ws)
			wbWantLost(t, ws)
			wbUserUntouched(t, root)
		})
	}
}

// Сценарий «Каталог копии заменён ссылкой на репозиторий пользователя».
func TestWorkspacePathSymlinkToUserRepoIsLost(t *testing.T) {
	for name, isolated := range map[string]bool{"связанная копия": false, "снимок": true} {
		t.Run(name, func(t *testing.T) {
			root, ws := wbSetup(t, isolated)
			if err := os.RemoveAll(ws.Path); err != nil {
				t.Fatal(err)
			}
			wbSymlink(t, root, ws.Path)
			wbWantLost(t, ws)
			wbUserUntouched(t, root)
		})
	}
}

// Сценарий «Кандидат закоммитил правку в копии».
func TestWorkspaceDiffKeepsCandidateCommit(t *testing.T) {
	for name, isolated := range map[string]bool{"связанная копия": false, "снимок": true} {
		t.Run(name, func(t *testing.T) {
			root, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			wbCommitAll(t, ws.Path)
			wbWantOwnDiff(t, ws)
			wbUserUntouched(t, root)
		})
	}
}

// Сценарий «Настройка снимка уводит рабочее дерево».
func TestSnapshotCoreWorktreeIgnored(t *testing.T) {
	root, ws := wbSetup(t, true)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	xfGit(t, ws.Path, "config", "core.worktree", root)
	wbWantOwnDiff(t, ws)
	wbUserUntouched(t, root)
}

// Сценарий «Регистрация пропала во время команды»: git — обёртка, которая убирает
// служебный каталог копии и завершается ошибкой.
func TestWorkspaceLostDuringCommand(t *testing.T) {
	root, ws := wbSetup(t, false)
	gitDir := xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nmv \"$WB_GIT_DIR\" \"$WB_GIT_DIR.gone\"\nexit 128\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Setenv("WB_GIT_DIR", gitDir)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+path)
	wbWantLost(t, ws)
	t.Setenv("PATH", path)
	wbUserUntouched(t, root)
}

// Отказ git при целой копии потерянной её не делает.
func TestWorkspaceGitFailureIsNotLost(t *testing.T) {
	_, ws := wbSetup(t, false)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho сбой >&2\nexit 128\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := ws.Diff(context.Background()); err == nil || errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("сбой git — обычная ошибка: %v", err)
	}
}

// Сценарий «Отмена контекста».
func TestWorkspaceCancelledIsNotLost(t *testing.T) {
	for name, isolated := range map[string]bool{"связанная копия": false, "снимок": true} {
		t.Run(name, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err := ws.Diff(ctx)
			if !errors.Is(err, context.Canceled) || errors.Is(err, gitx.ErrWorkspaceLost) {
				t.Fatalf("отмена контекста: %v", err)
			}
		})
	}
}

// Служебный каталог связанной копии подменён ссылкой или остался без HEAD — копия потеряна.
func TestWorkspaceGitDirForgedIsLost(t *testing.T) {
	for name, forge := range map[string]func(t *testing.T, root, gitDir string){
		"ссылка на .git пользователя": func(t *testing.T, root, gitDir string) {
			if err := os.RemoveAll(gitDir); err != nil {
				t.Fatal(err)
			}
			wbSymlink(t, filepath.Join(root, ".git"), gitDir)
		},
		"нет HEAD": func(t *testing.T, _, gitDir string) {
			if err := os.Remove(filepath.Join(gitDir, "HEAD")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, ws := wbSetup(t, false)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			forge(t, root, xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir"))
			wbWantLost(t, ws)
			wbUserUntouched(t, root)
		})
	}
}

// Отмена важнее пропажи: прерванный прогон не выдаётся за потерянную копию.
func TestWorkspaceCancelledWhileLost(t *testing.T) {
	_, ws := wbSetup(t, false)
	gitDir := xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nmv \"$WB_GIT_DIR\" \"$WB_GIT_DIR.gone\"\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WB_GIT_DIR", gitDir)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		// Отмена — только после того, как служебный каталог исчез.
		for {
			if _, err := os.Lstat(gitDir); err != nil {
				cancel()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	_, err := ws.Diff(ctx)
	if err == nil || errors.Is(err, gitx.ErrWorkspaceLost) || ctx.Err() == nil {
		t.Fatalf("отмена во время пропажи копии: %v", err)
	}
}
