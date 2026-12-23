package chat_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/workspace"
)

func TestChatBusySource(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	id := e.create() // старый диалог без привязки к копии
	git := swmGit(e)
	git("switch", "-qC", "dev")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	unlock, err := e.svc.LockCopy(ctx, e.root)
	e.must(err)
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	_, err = e.svc.Create(ctx, e.root)
	wtErr(t, err, "source folder is busy")
	all, err := e.store.Sessions(ctx, e.root, "")
	e.must(err)
	if len(all) != 1 || all[0].ID != id {
		t.Fatal("left an empty chat behind")
	}
	v := viewTree(e, id, "summary", "")
	if v.State != "choose" || v.SourceBranch != "dev" || v.Token == "" {
		t.Fatal(v)
	}
	_, err = e.svc.Worktree(ctx, id, "create", v.Token, nil)
	wtErr(t, err, "source folder is busy")
	if wtTree(e, id).ID != "" {
		t.Fatal("reserved a copy while the source was busy")
	}
	unlock()
	unlock = nil
	if got := viewTree(e, id, "create", v.Token); got.State != "ready" || got.Base != v.Base {
		t.Fatal(got)
	}
}

// Задерживаем переключение после захвата каталога, перед повторным обзором.
type switchBarrier struct {
	workspace.CopyLocks
	locked, resume chan struct{}
}

func (b switchBarrier) LockCopy(ctx context.Context, root string) (func(), error) {
	unlock, err := b.CopyLocks.LockCopy(ctx, root)
	if err != nil {
		return nil, err
	}
	close(b.locked)
	select {
	case <-b.resume:
		return unlock, nil
	case <-ctx.Done():
		unlock()
		return nil, ctx.Err()
	}
}

func TestSwitchDuringChatCopy(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	id := e.create() // старый диалог без привязки к копии
	git := swmGit(e)
	git("switch", "-qc", "before-switch")
	git("branch", "-f", "dev")
	e.write("local.txt", "untracked")
	v := viewTree(e, id, "summary", "")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	barrier := switchBarrier{e.svc, make(chan struct{}), make(chan struct{})}
	ws := workspace.New(workspace.NewGit(nil), workspace.HistorySessions(e.store), workspace.HistoryRuns(e.store), e.svc, time.Now).
		WithCopyLocks(barrier).WithBranchOps(workspace.NewBranchOps(nil))
	switched := make(chan error, 1)
	go func() { switched <- ws.Switch(ctx, e.root, "dev") }()
	select {
	case <-barrier.locked:
	case err := <-switched:
		t.Fatal("switch missed the barrier", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	copied := make(chan error, 1)
	go func() {
		_, err := e.svc.Worktree(ctx, id, "create", v.Token, nil)
		copied <- err
	}()
	for !e.svc.DialogLocked(id) {
		select {
		case err := <-copied:
			t.Fatal("copy missed the barrier", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	close(barrier.resume)
	var refusal *workspace.Refusal
	if err := <-switched; !errors.As(err, &refusal) || refusal.Kind != workspace.RefusalBusy {
		t.Fatal("switch must refuse a busy copy", err)
	}
	e.must(<-copied)
	if wtTree(e, id).State != "ready" || git("branch", "--show-current") != v.SourceBranch {
		t.Fatal("copy was not prepared on the original branch")
	}
	e.must(ws.WithCopyLocks(e.svc).Switch(ctx, e.root, "dev"))
	if got := viewTree(e, e.create(), "summary", ""); got.SourceBranch != "dev" {
		t.Fatal(got)
	}
}
