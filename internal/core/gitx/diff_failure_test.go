package gitx_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а candidate-diff-failure: неисправный индекс копии
// восстанавливается, прочий отказ git — распознаваемая ошибка ErrDiffFailed.

var dfKinds = map[string]bool{"связанная копия": false, "снимок": true}

// dfGitDir — служебный каталог git рабочей копии.
func dfGitDir(t *testing.T, ws *gitx.Workspace) string {
	t.Helper()
	return xfGit(t, ws.Path, "rev-parse", "--absolute-git-dir")
}

// dfBreak возвращает способы испортить индекс служебного каталога dir.
func dfBreak() map[string]func(t *testing.T, dir string) {
	lock := func(t *testing.T, dir string) { wbWrite(t, filepath.Join(dir, "index.lock"), "") }
	junk := func(t *testing.T, dir string) {
		wbWrite(t, filepath.Join(dir, "index"), "мусор вместо индекса")
	}
	return map[string]func(t *testing.T, dir string){
		"index.lock":         lock,
		"мусор в index":      junk,
		"мусор и index.lock": func(t *testing.T, dir string) { junk(t, dir); lock(t, dir) },
	}
}

// Сценарии «Остался index.lock», «Испорчен index».
func TestDiffRestoresBrokenIndex(t *testing.T) {
	for kind, isolated := range dfKinds {
		for name, spoil := range dfBreak() {
			t.Run(kind+"/"+name, func(t *testing.T) {
				root, ws := wbSetup(t, isolated)
				wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
				spoil(t, dfGitDir(t, ws))
				wbWantOwnDiff(t, ws)
				wbUserUntouched(t, root)
			})
		}
	}
}

// Сценарий «Отслеживаемый файл под .gitignore»: индекс строится из базового коммита.
func TestDiffRestoredIndexKeepsIgnoredTrackedFile(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			repo, root := xfRepo(t)
			wbWrite(t, filepath.Join(root, ".gitignore"), "*.gen\n")
			wbWrite(t, filepath.Join(root, "keep.gen"), "x\n")
			xfGit(t, root, "add", "-f", "keep.gen")
			wbCommitAll(t, root)
			ws, err := repo.CreateWorkspace(context.Background(), gitx.WorkspaceOptions{
				TaskID: "df", Name: "c1", BaseCommit: "HEAD", IsolatedSnapshot: isolated,
			})
			if err != nil {
				t.Fatal(err)
			}
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			dfBreak()["мусор в index"](t, dfGitDir(t, ws))
			wbWantOwnDiff(t, ws)
		})
	}
}

// Сценарий «Добавленный принудительно файл»: index.lock не повод забыть индекс.
func TestDiffKeepsForcedFileAfterLock(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, ".gitignore"), "*.gen\n")
			wbWrite(t, filepath.Join(ws.Path, "out.gen"), "нужный файл\n")
			xfGit(t, ws.Path, "add", "-f", "out.gen")
			wbWrite(t, filepath.Join(dfGitDir(t, ws), "index.lock"), "")
			d, err := ws.Diff(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(d.Patch, "+нужный файл") {
				t.Fatalf("файл, добавленный через git add -f, пропал из патча:\n%s", d.Patch)
			}
		})
	}
}

// Сценарий «Перечень изменений».
func TestChangesSinceRestoresBrokenIndex(t *testing.T) {
	for name, spoil := range dfBreak() {
		t.Run(name, func(t *testing.T) {
			root, ws := wbSetup(t, false)
			wbWrite(t, filepath.Join(ws.Path, "x_test.go"), "package x\n")
			spoil(t, dfGitDir(t, ws))
			ch, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ch.Added, []string{"x_test.go"}) || len(ch.Modified) != 0 || len(ch.Deleted) != 0 {
				t.Fatalf("перечень изменений: %+v", ch)
			}
			wbUserUntouched(t, root)
		})
	}
}

// dfWantFailed — ошибка распознаётся как ErrDiffFailed и содержит текст git.
func dfWantFailed(t *testing.T, ws *gitx.Workspace, text string) {
	t.Helper()
	d, err := ws.Diff(context.Background())
	if !errors.Is(err, gitx.ErrDiffFailed) || errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("Diff: ожидали ErrDiffFailed, получили %v; патч:\n%s", err, d.Patch)
	}
	if !strings.Contains(err.Error(), text) {
		t.Fatalf("в ошибке нет ответа git %q: %v", text, err)
	}
}

// Сценарий «Пустой репозиторий внутри копии»; настоящая причина видна и тогда,
// когда её заслонял index.lock.
func TestDiffFailureIsRecognized(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind+"/git init в подкаталоге", func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
			dfWantFailed(t, ws, "sub/")
		})
		t.Run(kind+"/git init и index.lock", func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
			wbWrite(t, filepath.Join(dfGitDir(t, ws), "index.lock"), "")
			dfWantFailed(t, ws, "sub/")
		})
		t.Run(kind+"/файл без прав", func(t *testing.T) {
			if os.Geteuid() == 0 {
				t.Skip("root читает файл без прав")
			}
			_, ws := wbSetup(t, isolated)
			secret := filepath.Join(ws.Path, "locked.txt")
			wbWrite(t, secret, "x\n")
			if err := os.Chmod(secret, 0); err != nil {
				t.Fatal(err)
			}
			dfWantFailed(t, ws, "locked.txt")
		})
	}
}

// Сценарий «Отказала команда после индексации»: git — обёртка, у которой отказывает
// write-tree или один из двух вызовов diff.
func TestDiffCommandFailureIsRecognized(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"write-tree", "--binary", "--numstat"} {
		t.Run(flag, func(t *testing.T) {
			_, ws := wbSetup(t, false)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			bin := t.TempDir()
			script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \"$DF_FLAG\" ]; then echo 'fatal: сбой диффа' >&2; exit 128; fi\ndone\nexec \"$DF_GIT\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DF_FLAG", flag)
			t.Setenv("DF_GIT", real)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			dfWantFailed(t, ws, "сбой диффа")
		})
	}
}

// Сценарий «Отмена и потеря копии».
func TestDiffFailureExcludesCancelAndLoss(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := ws.Diff(ctx); !errors.Is(err, context.Canceled) || errors.Is(err, gitx.ErrDiffFailed) {
				t.Fatalf("отмена контекста: %v", err)
			}
			if err := os.RemoveAll(ws.Path); err != nil {
				t.Fatal(err)
			}
			if _, err := ws.Diff(context.Background()); !errors.Is(err, gitx.ErrWorkspaceLost) || errors.Is(err, gitx.ErrDiffFailed) {
				t.Fatalf("потеря копии: %v", err)
			}
		})
	}
}

// Сценарий «Новый репозиторий без коммитов»: ошибка называет ответ git.
func TestLostSnapshotNamesGitAnswer(t *testing.T) {
	_, ws := wbSetup(t, true)
	wbDropGit(t, ws)
	xfGit(t, ws.Path, "init", "-q", "-b", "main")
	_, err := ws.Diff(context.Background())
	if !errors.Is(err, gitx.ErrWorkspaceLost) || !strings.Contains(err.Error(), "fatal:") {
		t.Fatalf("ошибка должна содержать ответ git: %v", err)
	}
}
