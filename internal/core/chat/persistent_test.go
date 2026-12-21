package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/persistent"
)

func TestPersistentChat(t *testing.T) {
	ctx := context.Background()
	box := &prmBox{}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("ready"), cxText("back")}}, fakeScript{}, box.options(t))
	c.send(c.id, "test")
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatal(got)
	}
	link, ok, e := c.store.ClaudeLink(ctx, c.id)
	if e != nil || !ok {
		t.Fatal(e)
	}
	b, e := c.svc.Identify(ctx, c.id, link.ClaudeID)
	c.must(e)
	other := c.create()
	if _, e = c.svc.Identify(ctx, other, b.Thread); e == nil {
		t.Fatal("other chat")
	}
	changed := b
	changed.Generation += "x"
	if _, e = c.svc.Invoke(ctx, changed, mcpserve.Call{}); e == nil {
		t.Fatal("stale worktree")
	}
	call := func(name, args string) mcpserve.Call {
		return mcpserve.Call{Name: name, Input: json.RawMessage(args), ToolUseID: "remote-" + name}
	}
	invoke := func(x mcpserve.Call) mcpserve.Result { r, e := c.svc.Invoke(ctx, b, x); c.must(e); return r }
	w := call("write_file", `{"path":"remote.txt","content":"ok"}`)
	c.must(c.svc.SetMode(ctx, c.id, chat.ModePlan))
	if _, e = c.svc.Invoke(ctx, b, w); e == nil {
		t.Fatal("plan write")
	}
	if _, e = c.svc.Invoke(ctx, b, call("read_session", `{}`)); e == nil {
		t.Fatal("cross chat")
	}
	if r := invoke(mcpserve.Call{}); strings.Contains(r.Content, `"name":"write_file"`) {
		t.Fatal("plan advertised write")
	}
	if got := invoke(call("terminal", `{"command":"echo x > blocked"}`)); !got.IsError {
		t.Fatal("plan terminal write")
	}
	wtGone(t, c.path("blocked"))
	c.must(c.svc.SetMode(ctx, c.id, chat.ModeBuild))
	if r := invoke(w); r.IsError || c.read("remote.txt") != "ok" {
		t.Fatal(r)
	}
	cmd := call("terminal", `{"command":"echo unsafe >> log"}`)
	c.must(c.svc.SetPermissions(ctx, c.id, chat.PermDeny))
	if r := invoke(cmd); !r.IsError || !strings.Contains(r.Content, "Deny") {
		t.Fatal(r)
	}
	c.must(c.svc.SetPermissions(ctx, c.id, chat.PermAsk))
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, e := c.svc.Invoke(wait, b, cmd); done <- e }()
	c.card(c.id, 1)
	if _, err := c.svc.Invoke(ctx, b, w); !errors.Is(err, persistent.ErrBusy) || !errors.Is(err, persistent.ErrRejected) {
		t.Fatalf("busy error lacks pre-execution marker: %v", err)
	}
	cancel()
	if <-done == nil {
		t.Fatal("cancel ignored")
	}
	if _, e = os.Stat(c.path("log")); !os.IsNotExist(e) {
		t.Fatal("command ran")
	}
	box.set(true)
	c.must(c.svc.SetPermissions(ctx, c.id, chat.PermSandbox))
	if r := invoke(call("terminal", `{"command":"make check"}`)); r.IsError || len(box.runs()) != 1 {
		t.Fatal(r)
	}
	c.send(c.id, "continue")
	if got := c.ended(c.id, 7); got.State != history.TurnDone {
		t.Fatal(got)
	}
	if resumed, e := c.svc.Identify(ctx, c.id, b.Thread); e != nil || resumed != b {
		t.Fatal("resume lost binding", e)
	}
	c.must(c.store.DropClaudeLink(ctx, c.id))
	if _, e = c.svc.Invoke(ctx, b, w); e == nil {
		t.Fatal("dropped link")
	}
}

func TestPersistentWorktreesAndSwarm(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("ready")}}, fakeScript{}, func(o *chat.Options) { o.WorktreeRoot = root; o.Swarm = &swmEngine{} })
	swmGit(c.chtEnv)
	v := viewTree(c.chtEnv, c.id, "status", "")
	v = viewTree(c.chtEnv, c.id, "create", v.Token)
	c.send(c.id, "test")
	if turn := c.ended(c.id, 1); turn.State != history.TurnDone {
		t.Fatal(turn)
	}
	l, _, e := c.store.ClaudeLink(ctx, c.id)
	c.must(e)
	b, e := c.svc.Identify(ctx, c.id, l.ClaudeID)
	c.must(e)
	other := c.create()
	second := wtTree(c.chtEnv, other)
	if second.Root == v.Root || second.Root == "" {
		t.Fatal("missing second worktree")
	}
	w := mcpserve.Call{Name: "write_file", Input: json.RawMessage(`{"path":"isolated.txt","content":"only A"}`), ToolUseID: "remote-write"}
	res, e := c.svc.Invoke(ctx, b, w)
	c.must(e)
	if res.IsError || wtRead(t, filepath.Join(v.Root, "isolated.txt")) != "only A" {
		t.Fatal(res)
	}
	wtGone(t, filepath.Join(second.Root, "isolated.txt"))
	wtGone(t, c.path("isolated.txt"))
	res, e = c.svc.Invoke(ctx, b, mcpserve.Call{Name: "start_swarm", Input: json.RawMessage(swmCall), ToolUseID: "remote-swarm"})
	c.must(e)
	if res.IsError || !strings.Contains(res.Content, "queued") {
		t.Fatal(res)
	}
	runs, e := c.store.Runs(ctx, c.id)
	c.must(e)
	if len(runs) != 1 {
		t.Fatal(runs)
	}
	swmWaitRun(c.chtEnv, c.id, runs[0].ID, history.RunRunning)
	wtSave(c.chtEnv, wtTree(c.chtEnv, c.id))
	if _, e = c.svc.Invoke(ctx, b, w); e == nil {
		t.Fatal("stale generation accepted")
	}
}

func TestAutomaticThreadLookup(t *testing.T) {
	ctx := context.Background()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("ready")}}, fakeScript{}, nil)
	c.send(c.id, "test")
	if turn := c.ended(c.id, 1); turn.State != history.TurnDone {
		t.Fatal(turn)
	}
	l, _, err := c.store.ClaudeLink(ctx, c.id)
	c.must(err)
	other := c.create()
	if b, e := c.svc.Identify(ctx, "", l.ClaudeID); e != nil || b.Session != c.id {
		t.Fatal("wrong chat", b, e)
	}
	if _, e := c.svc.Identify(ctx, "", "unknown"); e == nil {
		t.Fatal("unknown thread")
	}
	l.SessionID = other
	c.must(c.store.SetClaudeLink(ctx, l))
	if _, e := c.svc.Identify(ctx, "", l.ClaudeID); e == nil {
		t.Fatal("ambiguous thread")
	}
	c.must(c.store.DropClaudeLink(ctx, other))
	c.must(c.store.DropClaudeLink(ctx, c.id))
	if _, e := c.svc.Identify(ctx, "", l.ClaudeID); e == nil {
		t.Fatal("link removed")
	}
}
