package persistent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/mcpserve"
)

type stub struct {
	runs    atomic.Int32
	busy    atomic.Bool
	waiting chan struct{}
	stopped chan struct{}
}

func (b *stub) Identify(_ context.Context, id, thread string) (Binding, error) {
	if id != "A" || thread != "thread-A" {
		return Binding{}, denied
	}
	return Binding{id, thread, "v1"}, nil
}
func (b *stub) Invoke(ctx context.Context, _ Binding, c mcpserve.Call) (mcpserve.Result, error) {
	if b.busy.Load() {
		return mcpserve.Result{}, errors.Join(ErrRejected, ErrBusy)
	}
	b.runs.Add(1)
	if c.Name == "wait" {
		close(b.waiting)
		<-ctx.Done()
		if b.stopped != nil {
			close(b.stopped)
		}
		return mcpserve.Result{}, ctx.Err()
	}
	return mcpserve.Result{Content: "private output"}, nil
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func home(t *testing.T) string {
	h := t.TempDir()
	// На macOS лимит пути Unix-сокета 103 байта, а имя теста бывает длиннее.
	if len(filepath.Join(directory(h), "mcp.sock")) < 104 {
		return h
	}
	h, e := os.MkdirTemp(os.TempDir(), "of-")
	must(t, e)
	t.Cleanup(func() { os.RemoveAll(h) })
	return h
}
func TestPersistentRegistration(t *testing.T) {
	h := home(t)
	s := New(h, "", "/Test App", &stub{})
	defer s.Close()
	if s.Status().Enabled {
		t.Fatal("not opt in")
	}
	must(t, os.MkdirAll(filepath.Dir(s.config), 0700))
	write := func(v string) { must(t, os.WriteFile(s.config, []byte(v), 0600)) }
	check := func(v string) {
		b, e := os.ReadFile(s.config)
		must(t, e)
		if string(b) != v {
			t.Fatal("unexpected TOML", string(b))
		}
	}
	for _, bad := range []string{"[mcp_servers.openfibe_remote]\ncommand='other'", "mcp_servers.openfibe_remote.command='other'", "[bad"} {
		write(bad)
		if s.Enable(s.Status().Version) == nil {
			t.Fatal("conflict")
		}
		check(bad)
	}
	ver := s.Status().Version
	before := "# keep\n[mcp_servers.other]\ncommand='test'"
	write(before)
	if s.Enable(ver) == nil {
		t.Fatal("stale version")
	}
	for range 2 {
		v := s.Status()
		must(t, s.Enable(v.Version))
		check(before + block(s.exe))
		must(t, s.Disable())
		check(before)
	}
	must(t, s.Enable(s.Status().Version))
	edited := before + block(s.exe) + "enabled = true\n"
	write(edited)
	if !errors.Is(s.Disable(), errConflict) || s.Status().Listening {
		t.Fatal("changed entry")
	}
	check(edited)
}

func TestPersistentOperations(t *testing.T) {
	h := home(t)
	ctx := context.Background()
	b := &stub{waiting: make(chan struct{})}
	s := New(h, "", "/app", b)
	defer func() { s.Close() }()
	must(t, s.Enable(s.Status().Version))
	key := strings.Repeat("a", 64)
	var q rpc
	q.Params.Name = "openfibe"
	q.Params.Meta.Thread = "thread-A"
	q.Params.Arguments.Action = "pair"
	send := func() mcpserve.Result { return forward(ctx, h, key, q) }
	if r := send(); !r.IsError || strings.Contains(r.Content, "five minutes") {
		t.Fatal("incomplete identity")
	}
	q.Params.Meta.Turn.Thread = q.Params.Meta.Thread
	r := send()
	_, code, _ := strings.Cut(r.Content, "minutes: ")
	if code == "" || s.Pair(ctx, "B", code) == nil {
		t.Fatal("wrong chat", r)
	}
	must(t, s.Pair(ctx, "A", code))
	if s.Pair(ctx, "A", code) == nil {
		t.Fatal("code reused")
	}
	q.Params.Arguments = arguments{"call", "write-001", "write_file", json.RawMessage(`{"content":"private input"}`)}
	if r = send(); r.IsError {
		t.Fatal(r)
	}
	if r = send(); r.Content != "completed" {
		t.Fatal(r)
	}
	q.Params.Arguments.Tool = "edit_file"
	if !send().IsError {
		t.Fatal("changed arguments")
	}
	if !forward(ctx, h, strings.Repeat("b", 64), q).IsError {
		t.Fatal("other process")
	}
	// Ответ на запуск не прочитан клиентом.
	c, e := net.Dial("unix", filepath.Join(s.dir, "mcp.sock"))
	must(t, e)
	must(t, json.NewEncoder(c).Encode(request{key, "thread-A", "call", "swarm-001", "start_swarm", nil}))
	deadline := time.Now().Add(time.Second * 3)
	for b.runs.Load() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if b.runs.Load() != 2 {
		t.Fatal("swarm did not start")
	}
	c.Close()
	must(t, s.Close())
	s = New(h, "", "/app", b)
	if !s.Status().Listening {
		t.Fatal(s.Status())
	}
	q.Params.Arguments = arguments{"status", "swarm-001", "", nil}
	if r = send(); !strings.Contains(r.Content, "completed") && !strings.Contains(r.Content, "interrupted") {
		t.Fatal(r)
	}
	q.Params.Arguments = arguments{"call", "swarm-001", "start_swarm", nil}
	send()
	if b.runs.Load() != 2 {
		t.Fatal("duplicate effect")
	}
	files, e := os.ReadDir(s.dir)
	must(t, e)
	for _, f := range files {
		if f.Type().IsRegular() {
			raw, e := os.ReadFile(filepath.Join(s.dir, f.Name()))
			must(t, e)
			if strings.Contains(string(raw), "private") || strings.Contains(string(raw), key) {
				t.Fatal("journal leak")
			}
		}
	}
	q.Params.Arguments = arguments{"call", "wait-001", "wait", nil}
	done := make(chan struct{})
	go func() { defer close(done); send() }()
	select {
	case <-b.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("no call")
	}
	must(t, s.Disable())
	<-done
	must(t, s.Enable(s.Status().Version))
	if !send().IsError || b.runs.Load() != 3 {
		t.Fatal("revoked grant restored")
	}
}

func TestPersistentBridge(t *testing.T) {
	h := home(t)
	b := &stub{waiting: make(chan struct{})}
	s := New(h, "", "/app", b)
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	in, w := io.Pipe()
	r, out := io.Pipe()
	defer r.Close()
	defer w.Close()
	end := make(chan error, 1)
	go func() { end <- Bridge(h, in, out); out.Close() }()
	scan := bufio.NewScanner(r)
	send := func(line string) { t.Helper(); _, e := io.WriteString(w, line+"\n"); must(t, e) }
	read := func() string {
		t.Helper()
		if !scan.Scan() {
			t.Fatal("missing reply", scan.Err())
		}
		return scan.Text()
	}
	send(`{"id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)
	if !strings.Contains(read(), "openfibe_remote") {
		t.Fatal("initialize")
	}
	send(`{"id":10,"method":"tools/call","params":{"arguments":{"operation":123}}}`)
	if !strings.Contains(read(), "-32602") {
		t.Fatal("bad argument")
	}
	send(`{"id":`)
	if !strings.Contains(read(), "-32700") {
		t.Fatal("bad JSON")
	}
	send(strings.Repeat("x", mcpserve.MaxBody+1))
	if !strings.Contains(read(), "-32700") {
		t.Fatal("oversized request")
	}
	send(`{"id":2,"method":"tools/list"}`)
	if !strings.Contains(read(), "openfibe") {
		t.Fatal("list")
	}
	send(`{"id":3,"method":"tools/call","params":{"name":"openfibe","arguments":{"action":"pair","threadId":"thread-A"}}}`)
	if strings.Contains(read(), "minutes: ") {
		t.Fatal("model identity")
	}
	call := func(id int, a string) {
		send(fmt.Sprintf(`{"id":%d,"method":"tools/call","params":{"name":"openfibe","_meta":{"threadId":"thread-A","x-codex-turn-metadata":{"thread_id":"thread-A"}},"arguments":%s}}`, id, a))
	}
	call(4, `{"action":"pair"}`)
	var result struct {
		Result struct{ Content []struct{ Text string } }
	}
	must(t, json.Unmarshal([]byte(read()), &result))
	_, code, _ := strings.Cut(result.Result.Content[0].Text, "minutes: ")
	must(t, s.Pair(context.Background(), "A", code))
	call(5, `{"action":"call","operation":"request-1","tool":"wait"}`)
	select {
	case <-b.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("tool not dispatched")
	}
	call(5, `{"action":"list"}`)
	if !strings.Contains(read(), "-32600") {
		t.Fatal("duplicate id")
	}
	call(6, `{"action":"list"}`)
	if !strings.Contains(read(), "private output") {
		t.Fatal("parallel request")
	}
	send(`{"method":"notifications/cancelled","params":{"requestId":5}}`)
	if !strings.Contains(read(), `"isError":true`) {
		t.Fatal("cancel not delivered")
	}
	must(t, w.Close())
	must(t, <-end)
}

func TestPersistentConfigExchange(t *testing.T) {
	h := home(t)
	s := New(h, "", "/app", &stub{})
	defer s.Close()
	must(t, os.MkdirAll(filepath.Dir(s.config), 0700))
	before := "# comment"
	must(t, os.WriteFile(s.config, []byte(before), 0600))
	must(t, s.Enable(s.Status().Version))
	extra := "[foreign]\nkey = 1\n"
	must(t, os.WriteFile(s.config, []byte(before+block(s.exe)+extra), 0600))
	must(t, s.Disable())
	got, e := os.ReadFile(s.config)
	must(t, e)
	if string(got) != before+"\n"+extra {
		t.Fatal(string(got))
	}
	tmp := filepath.Join(filepath.Dir(s.config), "swapped")
	must(t, os.WriteFile(tmp, []byte("other edit"), 0600))
	if keep, e := undoExchange(tmp, s.config, got); keep || !errors.Is(e, errConflict) {
		t.Fatal(keep, e)
	}
	if data, e := os.ReadFile(s.config); e != nil || string(data) != "other edit" {
		t.Fatal(string(data), e)
	}
	if keep, e := undoExchange(tmp, s.config, got); !keep || e == nil {
		t.Fatal("lost second edit")
	}
}

func TestPersistentRecoverState(t *testing.T) {
	h := home(t)
	s := New(h, "", "/app", &stub{})
	must(t, s.Enable(s.Status().Version))
	must(t, s.Close())
	must(t, os.WriteFile(s.file(), []byte("broken"), 0600))
	s = New(h, "", "/app", &stub{})
	defer s.Close()
	if v := s.Status(); !v.Repair || v.Listening || !v.Registered {
		t.Fatal(v)
	}
	must(t, s.Disable())
	if v := s.Status(); v.Repair || v.Enabled || !v.Registered || v.Problem == "" {
		t.Fatal(v)
	}
	raw, e := os.ReadFile(s.config)
	must(t, e)
	if string(raw) != block(s.exe) {
		t.Fatal("unconfirmed block removed")
	}
}

func TestPersistentFrameBoundaryAndEOF(t *testing.T) {
	h := home(t)
	b := &stub{waiting: make(chan struct{}), stopped: make(chan struct{})}
	s := New(h, "", "/app", b)
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	k := strings.Repeat("f", 64)
	_, code, _ := strings.Cut(s.handle(context.Background(), request{Key: k, Thread: "thread-A", Action: "pair"}).Content, "minutes: ")
	must(t, s.Pair(context.Background(), "A", code))
	c, e := net.Dial("unix", filepath.Join(s.dir, "mcp.sock"))
	must(t, e)
	defer c.Close()
	q := request{Key: k, Thread: "thread-A", Action: "call", Tool: "wait", Operation: "test-512", Input: json.RawMessage(`""`)}
	raw, e := json.Marshal(q)
	must(t, e)
	q.Input = json.RawMessage(`"` + strings.Repeat("x", 512-len(raw)) + `"`)
	raw, e = json.Marshal(q)
	must(t, e)
	if len(raw) != 512 {
		t.Fatal(len(raw))
	}
	_, e = c.Write(raw)
	must(t, e)
	select {
	case <-b.waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("missing call")
	}
	_, e = c.Write([]byte("\n"))
	must(t, e)
	select {
	case <-b.stopped:
		t.Fatal("newline cancelled operation")
	case <-time.After(50 * time.Millisecond):
	}
	must(t, c.Close())
	select {
	case <-b.stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("EOF did not cancel call")
	}
	if !s.Status().Listening {
		t.Fatal("server stopped")
	}
}

func TestPersistentBusy(t *testing.T) {
	h := home(t)
	b := &stub{}
	s := New(h, "", "/app", b)
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	ctx := context.Background()
	q := request{Key: strings.Repeat("a", 64), Thread: "thread-A", Action: "pair"}
	_, code, _ := strings.Cut(s.handle(ctx, q).Content, "minutes: ")
	must(t, s.Pair(ctx, "A", code))
	q.Action, q.Tool, q.Operation = "call", "read_file", "read-0001"
	b.busy.Store(true)
	rejected := s.handle(ctx, q)
	if !rejected.IsError || !strings.Contains(rejected.Content, "idle") || !strings.Contains(rejected.Content, "new operation ID") {
		t.Fatal(rejected)
	}
	b.busy.Store(false)
	if r := s.handle(ctx, q); r.Content != rejected.Content || !r.IsError {
		t.Fatal("lost reservation", r)
	}
	q.Operation = "read-0002"
	if r := s.handle(ctx, q); r.IsError || b.runs.Load() != 1 {
		t.Fatal("new operation", r)
	}
}

func TestPersistentExternallyRepairedState(t *testing.T) {
	h := home(t)
	s := New(h, "", "/app", &stub{})
	must(t, s.Enable(s.Status().Version))
	must(t, s.Close())
	old, err := os.ReadFile(s.file())
	must(t, err)
	must(t, os.WriteFile(s.file(), []byte("{"), 0600))
	s = New(h, "", "/app", &stub{})
	defer s.Close()
	must(t, os.WriteFile(s.file(), old, 0600))
	if s.Disable() == nil {
		t.Fatal("expected fresh user decision")
	}
	if v := s.Status(); v.Repair || !v.Enabled || v.Listening || !v.Registered {
		t.Fatal(v)
	}
	must(t, s.Disable())
	if v := s.Status(); v.Enabled || v.Listening || v.Registered {
		t.Fatal(v)
	}
}

type delayed struct {
	stub
	entered, release chan struct{}
}

func (b *delayed) Identify(ctx context.Context, id, thread string) (Binding, error) {
	close(b.entered)
	<-b.release
	return b.stub.Identify(ctx, id, thread)
}

func TestPersistentPairDuringRevoke(t *testing.T) {
	h := home(t)
	b := &delayed{entered: make(chan struct{}), release: make(chan struct{})}
	s := New(h, "", "/app", b)
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	ctx := context.Background()
	_, code, _ := strings.Cut(s.handle(ctx, request{Key: strings.Repeat("b", 64), Thread: "thread-A", Action: "pair"}).Content, "minutes: ")
	paired := make(chan error, 1)
	go func() { paired <- s.Pair(ctx, "A", code) }()
	<-b.entered
	disabled := make(chan error, 1)
	go func() { disabled <- s.Disable() }()
	select {
	case e := <-disabled:
		close(b.release)
		must(t, e)
	case <-time.After(3 * time.Second):
		close(b.release)
		t.Fatal("revocation blocked by identification")
	}
	if <-paired == nil || s.Status().Paired > 0 {
		t.Fatal("stale code restored access")
	}
}

type writeProbe struct {
	stub
	target  string
	written chan struct{}
}

func (b *writeProbe) Invoke(ctx context.Context, _ Binding, _ mcpserve.Call) (mcpserve.Result, error) {
	if b.runs.Add(1) != 1 {
		return failure("duplicate"), nil
	}
	if e := os.WriteFile(b.target, []byte("first"), 0600); e != nil {
		return mcpserve.Result{}, e
	}
	close(b.written)
	<-ctx.Done()
	// Файл записан, но доставить ответ уже некому.
	return mcpserve.Result{Content: "done"}, nil
}

func TestPersistentLostWriteResponse(t *testing.T) {
	h := home(t)
	b := &writeProbe{target: filepath.Join(h, "saved"), written: make(chan struct{})}
	s := New(h, "", "/app", b)
	defer func() { s.Close() }()
	must(t, s.Enable(s.Status().Version))
	q := request{Key: strings.Repeat("c", 64), Thread: "thread-A", Action: "pair"}
	ctx := context.Background()
	_, code, _ := strings.Cut(s.handle(ctx, q).Content, "minutes: ")
	must(t, s.Pair(ctx, "A", code))
	q.Action, q.Tool, q.Operation = "call", "write_file", "write-002"
	c, e := net.Dial("unix", filepath.Join(s.dir, "mcp.sock"))
	must(t, e)
	must(t, json.NewEncoder(c).Encode(q))
	select {
	case <-b.written:
	case <-time.After(3 * time.Second):
		t.Fatal("missing write")
	}
	must(t, c.Close())
	must(t, s.Close())
	must(t, os.WriteFile(b.target, []byte("manual edit"), 0600))
	s = New(h, "", "/app", b)
	if r := s.handle(ctx, q); r.IsError || r.Content != "completed" {
		t.Fatal(r)
	}
	if data, e := os.ReadFile(b.target); e != nil || string(data) != "manual edit" || b.runs.Load() != 1 {
		t.Fatal(string(data), e)
	}
}
