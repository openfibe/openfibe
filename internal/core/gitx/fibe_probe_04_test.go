package gitx_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

func probeRepo(t *testing.T) *gitx.Repo {
	t.Helper()
	root := t.TempDir()
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = root
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "user.email", "t@t")
	run("config", "user.name", "t")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "init")
	return gitx.NewRepo(root)
}

// Параллельное создание и удаление рабочих копий одного Repo не даёт сбоев.
func TestProbeConcurrentWorkspaces(t *testing.T) {
	repo := probeRepo(t)
	ctx := context.Background()
	for round := 0; round < 3; round++ {
		const n = 8
		wss := make([]*gitx.Workspace, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				wss[i], errs[i] = repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{
					TaskID: "t", Name: fmt.Sprintf("c%d", i), BaseCommit: "HEAD"})
			}(i)
		}
		wg.Wait()
		for i, e := range errs {
			if e != nil {
				t.Fatalf("раунд %d, копия %d: %v", round, i, e)
			}
			if _, err := os.Stat(filepath.Join(wss[i].Path, "a.txt")); err != nil {
				t.Fatalf("нет файла в копии %d: %v", i, err)
			}
		}
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				errs[i] = wss[i].Cleanup(ctx)
			}(i)
		}
		wg.Wait()
		for i, e := range errs {
			if e != nil {
				t.Fatalf("cleanup %d: %v", i, e)
			}
		}
	}
}

// Повторное создание копии с тем же именем после удаления каталога без Cleanup проходит.
func TestProbeRecreateAfterDirRemoved(t *testing.T) {
	repo := probeRepo(t)
	ctx := context.Background()
	opts := gitx.WorkspaceOptions{TaskID: "t", Name: "x", BaseCommit: "HEAD"}
	ws, err := repo.CreateWorkspace(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(ws.Path); err != nil {
		t.Fatal(err)
	}
	ws2, err := repo.CreateWorkspace(ctx, opts)
	if err != nil {
		t.Fatalf("повторное создание: %v", err)
	}
	if err := ws2.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
}
