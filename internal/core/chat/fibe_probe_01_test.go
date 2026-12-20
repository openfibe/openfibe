package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Замок копии через симлинк на корень — тот же замок.
func TestProbeLockCopySymlinkAlias(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e := chtNew(t, chtNewStand(t, chtSteps(chtText("ok"))), nil)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(e.root, link); err != nil {
		t.Skip(err)
	}
	unlock, err := e.svc.LockCopy(ctx, e.root)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan func(), 1)
	go func() {
		u, err := e.svc.LockCopy(ctx, link)
		if err == nil {
			got <- u
		}
	}()
	select {
	case u := <-got:
		u()
		t.Fatal("lock via symlink acquired while the root was held")
	case <-time.After(300 * time.Millisecond):
	}
	unlock()
	select {
	case u := <-got:
		u()
	case <-time.After(5 * time.Second):
		t.Fatal("lock via symlink did not proceed after unlock")
	}
}
