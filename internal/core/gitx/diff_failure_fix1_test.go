package gitx_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Замороженные тесты change'а candidate-diff-failure, круг fix1 (ревью b39f611).

// dfCloseObjects закрывает на запись базу объектов в каталоге .git и возвращает
// права после теста.
func dfCloseObjects(t *testing.T, gitDir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root пишет в закрытый каталог")
	}
	set := func(mode fs.FileMode) {
		err := filepath.WalkDir(filepath.Join(gitDir, "objects"), func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return err
			}
			return os.Chmod(p, mode)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	set(0o555)
	t.Cleanup(func() { set(0o755) })
}

// Сценарий «На месте index ссылка или каталог».
func TestDiffRestoreReplacesForeignIndex(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind+"/ссылка", func(t *testing.T) {
			root, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			foreign := filepath.Join(t.TempDir(), "важное.txt")
			wbWrite(t, foreign, "текст пользователя\n")
			index := filepath.Join(dfGitDir(t, ws), "index")
			if err := os.Remove(index); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(foreign, index); err != nil {
				t.Fatal(err)
			}
			wbWantOwnDiff(t, ws)
			wbUserUntouched(t, root)
			if got, err := os.ReadFile(foreign); err != nil || string(got) != "текст пользователя\n" {
				t.Fatalf("посторонний файл изменён: %v, %q", err, got)
			}
		})
		for _, name := range []string{"index", "index.lock"} {
			t.Run(kind+"/каталог "+name, func(t *testing.T) {
				_, ws := wbSetup(t, isolated)
				wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
				path := filepath.Join(dfGitDir(t, ws), name)
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0o755); err != nil {
					t.Fatal(err)
				}
				wbWrite(t, filepath.Join(path, "x"), "x\n")
				wbWantOwnDiff(t, ws)
			})
		}
	}
}

// Индекс строится из базового коммита, а не из HEAD, который кандидат увёл.
func TestDiffRestoredIndexIgnoresMovedHead(t *testing.T) {
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			dir := dfGitDir(t, ws)
			xfGit(t, ws.Path, "symbolic-ref", "HEAD", "refs/heads/nowhere")
			dfBreak()["мусор в index"](t, dir)
			wbWantOwnDiff(t, ws)
		})
	}
}

// Сценарий «Новый индекс не построился»: git — обёртка, у которой отказывает read-tree.
func TestDiffStopsWhenIndexNotRebuilt(t *testing.T) {
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for kind, isolated := range dfKinds {
		t.Run(kind, func(t *testing.T) {
			_, ws := wbSetup(t, isolated)
			wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
			dfBreak()["мусор в index"](t, dfGitDir(t, ws))
			bin := t.TempDir()
			script := "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = read-tree ]; then echo 'fatal: сбой индекса' >&2; exit 128; fi\ndone\nexec \"$DF_GIT\" \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DF_GIT", real)
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			dfWantFailed(t, ws, "сбой индекса")
		})
	}
}

// Сценарий «Пустой репозиторий внутри копии»: перечень изменений отказывает той же ошибкой.
func TestChangesSinceFailureIsRecognized(t *testing.T) {
	_, ws := wbSetup(t, false)
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	_, err := ws.ChangesSince(context.Background(), ws.BaseCommit)
	if !errors.Is(err, gitx.ErrDiffFailed) || !strings.Contains(err.Error(), "sub/") {
		t.Fatalf("ожидали ErrDiffFailed с ответом git: %v", err)
	}
}

// Сценарий «Репозиторий пользователя закрыт на запись»: сбой машины, не кандидата.
func TestDiffMachineFailureIsNotCandidates(t *testing.T) {
	root, ws := wbSetup(t, false)
	// Отказ по вине кандидата: пробная запись проходит. Следующая проба должна
	// писать новый объект, готовый git не переписывает.
	xfGit(t, ws.Path, "init", "-q", "-b", "main", "sub")
	dfWantFailed(t, ws, "sub/")
	if err := os.RemoveAll(filepath.Join(ws.Path, "sub")); err != nil {
		t.Fatal(err)
	}
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	dfCloseObjects(t, filepath.Join(root, ".git"))
	d, err := ws.Diff(context.Background())
	if err == nil || errors.Is(err, gitx.ErrDiffFailed) || errors.Is(err, gitx.ErrWorkspaceLost) {
		t.Fatalf("ожидали общую ошибку, получили %v; патч:\n%s", err, d.Patch)
	}
	if !strings.Contains(err.Error(), "objects") {
		t.Fatalf("в ошибке нет ответа git: %v", err)
	}
}

// Сценарий «Кандидат закрыл базу объектов снимка»; исходная ошибка видна в цепочке.
func TestDiffClosedSnapshotObjectsAreCandidates(t *testing.T) {
	_, ws := wbSetup(t, true)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	dfCloseObjects(t, filepath.Join(ws.Path, ".git"))
	dfWantFailed(t, ws, "objects")
	_, err := ws.Diff(context.Background())
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("исходная ошибка git пропала из цепочки: %v", err)
	}
}
