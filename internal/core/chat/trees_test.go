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
	"github.com/openfibe/openfibe/internal/core/run"
)

func isolatedChat(t *testing.T) (*chtEnv, *swmEngine) {
	root := t.TempDir()
	g := &swmEngine{}
	stand := chtNewStand(t, chtSteps(chtCalls(chtCall("w1", "write_file", `{"path":"one","content":"from A"}`)), chtText("ok"), chtText("next")))
	e := chtNew(t, stand, func(o *chat.Options) { o.WorktreeRoot = root; o.Swarm = g })
	return e, g
}
func viewTree(e *chtEnv, id, action, token string, paths ...string) chat.TreeView {
	e.t.Helper()
	v, err := e.svc.Worktree(context.Background(), id, action, token, paths)
	e.must(err)
	return v
}
func TestIsolatedSessionFlow(t *testing.T) {
	t.Parallel()
	e, g := isolatedChat(t)
	ctx := t.Context()
	git := swmGit(e)
	head := git("rev-parse", "HEAD")
	a, b := e.create(), e.create()
	va, vb := viewTree(e, a, "status", ""), viewTree(e, b, "status", "")
	if va.State != "ready" || vb.State != "ready" || va.Root == vb.Root || va.Root == e.root || va.Branch == vb.Branch {
		t.Fatal(va, vb)
	}
	e.send(a, "write")
	if turn := e.ended(a, 1); turn.State != history.TurnDone {
		t.Fatal(turn)
	}
	read := func(root, p string) string {
		v, err := os.ReadFile(filepath.Join(root, p))
		e.must(err)
		return string(v)
	}
	if read(va.Root, "one") != "from A" {
		t.Fatal("wrong root")
	}
	for _, root := range []string{e.root, vb.Root} {
		if _, err := os.Stat(filepath.Join(root, "one")); !os.IsNotExist(err) {
			t.Fatal("leaked edit")
		}
	}
	msgs := e.open(a).Messages
	fork, err := e.svc.Fork(ctx, a, msgs[0].ID)
	e.must(err)
	vf := viewTree(e, fork.ID, "status", "")
	if vf.State != "choose" || vf.Source != va.Root {
		t.Fatal(vf)
	}
	vf = viewTree(e, fork.ID, "create", vf.Token)
	if vf.Root == va.Root {
		t.Fatal("fork shared parent")
	}
	e.restart()
	if after := viewTree(e, a, "status", ""); after.Root != va.Root || read(after.Root, "one") != "from A" {
		t.Fatal(after)
	}
	preview, err := e.svc.PreviewRevert(ctx, a, msgs[0].ID)
	e.must(err)
	if len(preview.Files) == 0 {
		t.Fatal("missing rollback")
	}
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		if err := swmBranch(spec.RepoRoot, spec.BaseRef, spec.TaskID, map[string][]byte{"a.go": []byte("package winner\n")}); err != nil {
			return nil, err
		}
		return swmReady(ctx, spec)
	})
	rr := swmPropose(e, a, "change")
	e.must(e.svc.ConfirmSwarm(ctx, a, rr.ID))
	swmWaitRun(e, a, rr.ID, history.RunFinished)
	if calls := g.calls(); len(calls) != 1 || calls[0].RepoRoot != va.Root || calls[0].BaseRef != head {
		t.Fatal(calls)
	}
	_, err = e.svc.ApplySwarm(ctx, a, rr.ID)
	e.must(err)
	if read(va.Root, "a.go") != "package winner\n" || e.read("a.go") != "package x\n" {
		t.Fatal("winner outside worktree")
	}
	e.must(os.WriteFile(filepath.Join(vb.Root, "a.go"), []byte("conflict"), 0644))
	stale := viewTree(e, b, "preview", "")
	diff := viewTree(e, a, "preview", "")
	if diff.Token == "" || !strings.Contains(diff.Diff, "winner") {
		t.Fatal(diff)
	}
	viewTree(e, a, "apply", diff.Token)
	if _, err = e.svc.Worktree(ctx, b, "apply", stale.Token, nil); err == nil {
		t.Fatal("missing conflict")
	}
	if git("rev-parse", "HEAD") != head || git("diff", "--cached") != "" || e.read("one") != "from A" {
		t.Fatal("source damaged")
	}
	if d := viewTree(e, a, "preview", ""); d.Diff != "" {
		t.Fatal(d)
	}
	if _, err = e.svc.Worktree(ctx, a, "remove", va.Root, nil); err == nil {
		t.Fatal("removed dirty copy")
	}
	e.must(e.svc.Delete(ctx, fork.ID))
	viewTree(e, fork.ID, "remove", vf.Root)
	if _, err = os.Stat(vf.Root); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestIsolatedSessionImport(t *testing.T) {
	t.Parallel()
	e, _ := isolatedChat(t)
	id := e.create()
	if viewTree(e, id, "status", "").State != "shared" {
		t.Fatal("non git")
	}
	e.write("before", "rename")
	git := swmGit(e)
	e.write("a.go", "staged")
	git("add", "a.go")
	e.write("a.go", "disk")
	e.write("keep", "leave")
	e.write(".env", "secret")
	e.write("bin", string(swmBinary))
	git("mv", "before", "after")
	e.must(os.Remove(filepath.Join(e.root, "go.mod")))
	v := viewTree(e, id, "status", "")
	if v.State != "choose" || slices.Contains(v.Paths, ".env") {
		t.Fatal(v)
	}
	if err := e.svc.Send(t.Context(), id, "do not run"); err == nil {
		t.Fatal("missing migration guard")
	}
	e.write("keep", "changed")
	if _, err := e.svc.Worktree(t.Context(), id, "create", v.Token, []string{"a.go"}); err == nil {
		t.Fatal("stale import")
	}
	v = viewTree(e, id, "status", "")
	v = viewTree(e, id, "create", v.Token, "a.go", "after", "go.mod", "bin")
	if v.State != "ready" || git("show", ":a.go") != "staged" || e.read("a.go") != "disk" {
		t.Fatal(v)
	}
	for _, name := range []string{"go.mod", "keep", "before", ".env"} {
		if _, err := os.Stat(filepath.Join(v.Root, name)); !os.IsNotExist(err) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"bin", "a.go", "after"} {
		b, err := os.ReadFile(filepath.Join(v.Root, name))
		e.must(err)
		if string(b) != e.read(name) {
			t.Fatal(name)
		}
	}
	if d := viewTree(e, id, "preview", ""); d.Diff != "" {
		t.Fatal(d)
	}
	e.must(os.Rename(v.Root, v.Root+".moved"))
	if s := viewTree(e, id, "status", ""); s.State != "unavailable" {
		t.Fatal(s)
	}
	if err := e.svc.Send(t.Context(), id, "stop"); err == nil {
		t.Fatal("fallback")
	}
}
