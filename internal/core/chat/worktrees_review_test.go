package chat_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Находки ревью isolate-chat-session-worktrees: ссылки, ответвление, пропавший
// каталог копии, проект в подкаталоге.

func TestWorktreeClaudeDirectory(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("Done.")}}}, func(o *chat.Options) { o.WorktreeRoot = home })
	swmGit(c.chtEnv)
	v := viewTree(c.chtEnv, c.id, "status", "")
	v = viewTree(c.chtEnv, c.id, "create", v.Token)
	rvtTurn(c.chtEnv, c.id, 1, "hi", 0)
	if runs := c.runs(); len(runs) != 1 || runs[0].Dir != v.Root {
		t.Fatalf("каталог Claude: %+v, ожидался %s", runs, v.Root)
	}
}

func TestWorktreeQueuedTurn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("ask", "ask_user", clQuestion)), chtText("ok"),
		chtCalls(chtCall("w", "write_file", `{"path":"queued.txt","content":"in copy"}`)), chtText("done")))
	e, _, _ := wtEnv(t, st, nil)
	swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	e.send(id, "ask")
	p := e.card(id, 1)
	_, err := e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "busy")
	e.send(id, "write")
	if len(e.open(id).Queue) != 1 {
		t.Fatal("очередь пуста")
	}
	_, err = e.svc.Worktree(ctx, id, "remove", v.Root, nil)
	wtErr(t, err, "busy")
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "blue"}}))
	e.ended(id, 2)
	if wtRead(t, filepath.Join(v.Root, "queued.txt")) != "in copy" {
		t.Fatal("запись очереди")
	}
	wtGone(t, e.path("queued.txt"))
}

// Ссылки не копируются и не переносятся, но и не мешают остальным путям.
func TestWorktreeSymlinksSkipped(t *testing.T) {
	t.Parallel()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	id := e.create() // старый диалог без привязки к копии
	swmGit(e)
	e.write("a.go", "package x // своё\n")
	e.must(os.Symlink("a.go", e.path("link")))
	v := viewTree(e, id, "status", "")
	if v.State != "choose" || !slices.Equal(v.Paths, []string{"a.go"}) || !slices.Equal(v.Skipped, []string{"link"}) {
		t.Fatalf("%+v", v)
	}
	v = viewTree(e, id, "create", v.Token, "a.go")
	if wtRead(t, filepath.Join(v.Root, "a.go")) != "package x // своё\n" {
		t.Fatal("правка не скопирована")
	}
	wtGone(t, filepath.Join(v.Root, "link"))
	wtWrite(t, filepath.Join(v.Root, "go.mod"), "module y\n")
	e.must(os.Symlink("go.mod", filepath.Join(v.Root, "l2")))
	p := viewTree(e, id, "preview", "")
	if !slices.Equal(p.Paths, []string{"go.mod"}) || !slices.Equal(p.Skipped, []string{"l2"}) || p.Token == "" {
		t.Fatalf("%+v", p)
	}
	viewTree(e, id, "apply", p.Token)
	if e.read("go.mod") != "module y\n" {
		t.Fatal("перенос рядом со ссылкой")
	}
	wtGone(t, e.path("l2"))
}

// Ответвление переносит в копию родителя; занятый родитель не принимает перенос,
// копию родителя с живыми ответвлениями не удалить; пропавшая копия удаляется.
func TestWorktreeForkTransfer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g, _ := wtEnv(t, chtNewStand(t, chtSteps(chtText("ok"))), nil)
	git := swmGit(e)
	a := e.create()
	va := viewTree(e, a, "status", "")
	rvtTurn(e, a, 1, "hi", 0)
	f, err := e.svc.Fork(ctx, a, wtUser(e, a)[0].ID)
	e.must(err)
	vf := viewTree(e, f.ID, "status", "")
	if vf.State != "ready" || vf.Source != va.Root || vf.Base != va.Base || vf.Root == va.Root {
		t.Fatal(vf)
	}
	_, err = e.svc.Worktree(ctx, a, "remove", va.Root, nil)
	wtErr(t, err, "forks of this chat")

	wtWrite(t, filepath.Join(vf.Root, "fork.txt"), "fork")
	g.set(swmHold)
	r := swmPropose(e, a, "hold")
	e.must(e.svc.ConfirmSwarm(ctx, a, r.ID))
	swmWaitRun(e, a, r.ID, history.RunRunning)
	p := viewTree(e, f.ID, "preview", "")
	_, err = e.svc.Worktree(ctx, f.ID, "apply", p.Token, nil)
	wtErr(t, err, "the parent chat")
	wtGone(t, filepath.Join(va.Root, "fork.txt"))
	e.must(e.svc.StopSwarm(ctx, a, r.ID))
	swmWaitRun(e, a, r.ID, history.RunInterrupted)
	p = viewTree(e, f.ID, "preview", "")
	viewTree(e, f.ID, "apply", p.Token)
	if wtRead(t, filepath.Join(va.Root, "fork.txt")) != "fork" {
		t.Fatal("перенос ответвления не в копию родителя")
	}
	wtGone(t, e.path("fork.txt"))

	// У родителя теперь есть местные правки. Без выбора форк их не получает.
	other, err := e.svc.Fork(ctx, a, wtUser(e, a)[0].ID)
	e.must(err)
	choice := viewTree(e, other.ID, "status", "")
	if choice.State != "choose" || !slices.Contains(choice.Paths, "fork.txt") {
		t.Fatal(choice)
	}
	clean := viewTree(e, other.ID, "create", choice.Token)
	wtGone(t, filepath.Join(clean.Root, "fork.txt"))
	viewTree(e, other.ID, "remove", clean.Root)

	// Удаление переписки родителя сохраняет назначение для ответвления.
	e.must(e.svc.Delete(ctx, a))
	wtWrite(t, filepath.Join(vf.Root, "fork.txt"), "after deletion")
	p = viewTree(e, f.ID, "preview", "")
	viewTree(e, f.ID, "apply", p.Token)
	if wtRead(t, filepath.Join(va.Root, "fork.txt")) != "after deletion" {
		t.Fatal("удаление истории сломало перенос")
	}
	e.must(os.Remove(filepath.Join(vf.Root, "fork.txt")))
	viewTree(e, f.ID, "remove", vf.Root)
	e.must(os.RemoveAll(va.Root))
	wtGone(t, va.Root)
	if got := viewTree(e, a, "remove", va.Root); got.State != "removed" {
		t.Fatal(got)
	}
	if strings.Contains(git("worktree", "list", "--porcelain"), va.Root) {
		t.Fatal("регистрация пропавшей копии осталась")
	}
	git("rev-parse", "--verify", va.Branch)
}

func TestWorktreeInterruptedParent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps(chtText("ok"))), nil)
	swmGit(e)
	a := e.create()
	rvtTurn(e, a, 1, "hi", 0)
	m := wtUser(e, a)[0].ID
	tr := wtTree(e, a)
	tr.Pending = tr.Baseline
	wtSave(e, tr)
	_, err := e.svc.Fork(ctx, a, m)
	wtErr(t, err, "parent chat")
	all, err := e.store.Sessions(ctx, e.root, "")
	e.must(err)
	if len(all) != 1 {
		t.Fatal("неудачное ответвление оставило диалог", all)
	}
	views, err := e.svc.Trees(ctx, e.root)
	e.must(err)
	if len(views) != 1 || views[0].State != "interrupted" {
		t.Fatal(views)
	}
	tr = wtTree(e, a)
	tr.Pending, tr.State = "", "preparing"
	wtSave(e, tr)
	_, err = e.svc.Fork(ctx, a, m)
	wtErr(t, err, "parent chat")
	viewTree(e, a, "remove", tr.Root)
	wtGone(t, tr.Root)
}

func TestWorktreeForeignGitEnv(t *testing.T) {
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	swmGit(e)
	other := t.TempDir()
	wtGit(e, other)("init", "-q")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, "index"))
	id := e.create()
	v := viewTree(e, id, "status", "")
	if v.State != "ready" {
		t.Fatal(v)
	}
	wtWrite(t, filepath.Join(v.Root, "new.txt"), "ours")
	p := viewTree(e, id, "preview", "")
	viewTree(e, id, "apply", p.Token)
	if e.read("new.txt") != "ours" {
		t.Fatal("файл вне проекта")
	}
	wtGone(t, filepath.Join(other, "new.txt"))
	wtGone(t, filepath.Join(other, "index"))
}

func TestWorktreeTransferKeepsStagedVersion(t *testing.T) {
	t.Parallel()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	git := swmGit(e)
	id := e.create()
	v := viewTree(e, id, "status", "")
	e.write("a.go", "staged")
	git("add", "a.go")
	e.write("a.go", "package x\n")
	wtWrite(t, filepath.Join(v.Root, "a.go"), "chat")
	p := viewTree(e, id, "preview", "")
	viewTree(e, id, "apply", p.Token)
	if e.read("a.go") != "chat" || git("show", ":a.go") != "staged" {
		t.Fatal("перенос изменил индекс или не записал файл")
	}
}

// Проект открыт в подкаталоге репозитория: копия и перенос — в том же подкаталоге.
func TestWorktreeSubdirectoryProject(t *testing.T) {
	t.Parallel()
	e, _, _ := wtEnv(t, chtNewStand(t, chtSteps()), nil)
	wtWrite(t, e.path("sub/a.txt"), "a")
	wtWrite(t, e.path("top.txt"), "top")
	swmGit(e)
	x, err := e.svc.Create(context.Background(), e.path("sub"))
	e.must(err)
	v := viewTree(e, x.ID, "status", "")
	if v.State != "ready" || filepath.Base(v.Root) != "sub" {
		t.Fatal(v)
	}
	wtWrite(t, filepath.Join(v.Root, "n.txt"), "new")
	wtWrite(t, filepath.Join(v.Root, "a.txt"), "changed")
	p := viewTree(e, x.ID, "preview", "")
	if !slices.Equal(p.Paths, []string{"a.txt", "n.txt"}) {
		t.Fatalf("%+v", p)
	}
	viewTree(e, x.ID, "apply", p.Token)
	if e.read("sub/n.txt") != "new" || e.read("sub/a.txt") != "changed" || e.read("top.txt") != "top" {
		t.Fatal("перенос из подкаталога")
	}
	if d := viewTree(e, x.ID, "preview", ""); len(d.Paths) != 0 {
		t.Fatal(d.Paths)
	}
}
