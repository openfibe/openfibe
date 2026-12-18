package gitx

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestPersistentTrees(t *testing.T) {
	ctx := t.Context()
	r := initTestRepo(t)
	runGit(t, r.Root, "switch", "--detach")
	writeTestFile(t, filepath.Join(r.Root, "sub/file"), "base")
	runGit(t, r.Root, "add", "sub")
	runGit(t, r.Root, "commit", "-qm", "sub")
	src := filepath.Join(r.Root, "sub")
	info, err := InspectCheckout(ctx, src)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, n := range []string{"a", "b"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			path := filepath.Join(parent, n)
			got, e := AddPersistent(ctx, src, path, "fibe/"+n, info.Head)
			if e != nil {
				t.Error(e)
				return
			}
			if got.Prefix != "sub/" || got.Head != info.Head || got.Branch != "fibe/"+n || got.GitDir == info.GitDir {
				t.Error(got)
			}
			if _, e = VerifyPersistent(ctx, filepath.Join(path, "sub"), got); e != nil {
				t.Error(e)
			}
			if _, e = AddPersistent(ctx, src, path, "another", info.Head); e == nil {
				t.Error("occupied path")
			}
			if e = os.WriteFile(filepath.Join(path, "sub/file"), []byte(n), 0644); e != nil {
				t.Error(e)
			}
			if e = RemovePersistent(ctx, path, got); e == nil {
				t.Error("dirty worktree removed")
			}
		}()
	}
	wg.Wait()
	if runGit(t, r.Root, "status", "--porcelain") != "" {
		t.Fatal("source changed")
	}
	if _, err = AddPersistent(ctx, src, filepath.Join(parent, "c"), "fibe/a", info.Head); err == nil {
		t.Fatal("occupied branch")
	}
	if _, err = AddPersistent(ctx, src, filepath.Join(parent, "d"), "d", "wrong"); err == nil {
		t.Fatal("stale head")
	}
	empty := t.TempDir()
	runGit(t, empty, "init")
	if _, err = InspectCheckout(ctx, empty); err == nil {
		t.Fatal("missing head")
	}
	runGit(t, filepath.Join(parent, "a"), "restore", "sub/file")
	got, err := InspectCheckout(ctx, filepath.Join(parent, "a"))
	if err != nil {
		t.Fatal(err)
	}
	if err = RemovePersistent(ctx, got.Top, got); err != nil {
		t.Fatal(err)
	}
	if runGit(t, src, "rev-parse", "fibe/a") != info.Head {
		t.Fatal("branch lost")
	}
}
