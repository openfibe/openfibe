package persistent

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/mcpserve"
)

type automaticBackend struct{ version string }

func (b *automaticBackend) Identify(_ context.Context, id, thread string) (Binding, error) {
	if (thread != "A" && thread != "B") || (id != "" && id != thread) {
		return Binding{}, denied
	}
	return Binding{thread, thread, b.version}, nil
}
func (b *automaticBackend) Invoke(_ context.Context, g Binding, _ mcpserve.Call) (mcpserve.Result, error) {
	return mcpserve.Result{Content: g.Session}, nil
}

func TestAutomaticRegistration(t *testing.T) {
	h := home(t)
	exe, e := os.Executable()
	must(t, e)
	cfg := filepath.Join(h, ".codex", "config.toml")
	open := func() *Service { return newService(h, "", exe, &automaticBackend{"v1"}, []string{exe}) }
	// Отсутствие Codex не должно создавать конфиг.
	s := newService(h, "", exe, &automaticBackend{"v1"}, nil)
	if _, e = os.Stat(cfg); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	must(t, s.Close())
	must(t, os.MkdirAll(filepath.Dir(cfg), 0700))
	foreign := []byte("[mcp_servers.openfibe_remote]\ncommand = 'foreign'\n")
	must(t, os.WriteFile(cfg, foreign, 0600))
	s = open()
	if v := s.Status(); v.Enabled || v.Problem == "" {
		t.Fatal(v)
	}
	raw, e := os.ReadFile(cfg)
	must(t, e)
	if string(raw) != string(foreign) {
		t.Fatal("overwrote foreign registration")
	}
	must(t, s.Close())
	must(t, os.WriteFile(cfg, []byte("# keep"), 0600))
	s = open()
	if v := s.Status(); !v.Registered || !v.Listening || !v.Automatic || v.Paired != 0 {
		t.Fatal(v)
	}
	epoch := s.saved.Epoch
	must(t, s.Close())
	s = open()
	if epoch == "" || s.saved.Epoch != epoch || !s.Status().Automatic {
		t.Fatal("lost registration")
	}
	must(t, s.Disable())
	must(t, s.Close())
	s = open()
	defer s.Close()
	if v := s.Status(); v.Enabled || v.Registered || v.Listening {
		t.Fatal("opt out lost", v)
	}
	must(t, s.Enable(s.Status().Version))
	if epoch == s.saved.Epoch {
		t.Fatal("old helper still authorized")
	}
}

func TestAutomaticBinding(t *testing.T) {
	h := home(t)
	ctx := context.Background()
	exe, e := os.Executable()
	must(t, e)
	b := &automaticBackend{"v1"}
	open := func() *Service { return newService(h, "", exe, b, []string{exe}) }
	s := open()
	defer func() { s.Close() }()
	epoch := s.saved.Epoch
	q := request{Key: strings.Repeat("a", 64), Thread: "A", Action: "list"}
	if !s.handle(ctx, q).IsError {
		t.Fatal("trusted thread without peer")
	}
	if r := s.dispatch(ctx, wireRequest{q, epoch}, true); r.IsError || r.Content != "A" {
		t.Fatal(r)
	}
	q.Key = strings.Repeat("b", 64)
	if r := s.dispatch(ctx, wireRequest{q, epoch}, true); r.IsError || r.Content != "A" {
		t.Fatal("new process", r)
	}
	q.Thread = "B"
	if r := s.dispatch(ctx, wireRequest{q, epoch}, true); r.IsError || r.Content != "B" {
		t.Fatal(r)
	}
	q.Thread = "unknown"
	if !s.dispatch(ctx, wireRequest{q, epoch}, true).IsError {
		t.Fatal("unknown chat")
	}
	must(t, s.Close())
	s = open()
	q.Thread = "A"
	if r := s.dispatch(ctx, wireRequest{q, epoch}, true); r.IsError || r.Content != "A" {
		t.Fatal("restart", r)
	}
	b.version = "v2"
	if !s.dispatch(ctx, wireRequest{q, epoch}, true).IsError {
		t.Fatal("stale worktree")
	}
	q.Action = "pair"
	_, code, _ := strings.Cut(s.dispatch(ctx, wireRequest{q, epoch}, true).Content, "minutes: ")
	must(t, s.Pair(ctx, "A", code))
	q.Action = "list"
	if r := s.dispatch(ctx, wireRequest{q, epoch}, true); r.IsError || r.Content != "A" {
		t.Fatal("confirmed new generation", r)
	}
	must(t, s.Disable())
	must(t, s.Enable(s.Status().Version))
	if !s.dispatch(ctx, wireRequest{q, epoch}, true).IsError {
		t.Fatal("stale helper")
	}
	if r := s.dispatch(ctx, wireRequest{q, s.saved.Epoch}, true); r.IsError || r.Content != "A" {
		t.Fatal(r)
	}
}

func TestAutomaticMigration(t *testing.T) {
	h := home(t)
	exe, e := os.Executable()
	must(t, e)
	s := New(h, "", exe, &stub{})
	must(t, s.Enable(s.Status().Version))
	before, e := os.ReadFile(s.config)
	must(t, e)
	must(t, s.Close())
	legacy := state{Block: block(exe), Grants: map[string]Binding{"existing": {Session: "A", Thread: "t", Generation: "g"}}}
	raw, e := json.Marshal(legacy)
	must(t, e)
	must(t, os.WriteFile(s.file(), raw, 0600))
	s = newService(h, "", exe, &stub{}, []string{exe})
	defer s.Close()
	if !s.Status().Automatic || s.saved.Epoch == "" || s.Status().Paired != 1 {
		t.Fatal(s.Status())
	}
	after, e := os.ReadFile(s.config)
	must(t, e)
	if string(after) != string(before) {
		t.Fatal("migration changed TOML")
	}
}

func TestAutomaticPeerOnUnixSocket(t *testing.T) {
	h := home(t)
	exe, e := os.Executable()
	must(t, e)
	_, parent := processFiles(os.Getpid())
	if parent == "" {
		t.Fatal("OS parent unavailable")
	}
	b := &automaticBackend{"v1"}
	client := filepath.Join(h, "current")
	must(t, os.Symlink(exe, client))
	s := newService(h, "", exe, b, []string{client})
	defer func() { s.Close() }()
	send := func() mcpserve.Result {
		c, e := net.Dial("unix", filepath.Join(s.dir, "mcp.sock"))
		must(t, e)
		defer c.Close()
		must(t, c.SetDeadline(time.Now().Add(5*time.Second)))
		must(t, json.NewEncoder(c).Encode(wireRequest{request{Key: strings.Repeat("a", 64), Thread: "A", Action: "list"}, s.saved.Epoch}))
		var r mcpserve.Result
		must(t, json.NewDecoder(c).Decode(&r))
		return r
	}
	if !send().IsError || s.Status().Verified {
		t.Fatal("wrong client trusted")
	}
	must(t, os.Symlink(parent, client+".new"))
	must(t, os.Rename(client+".new", client))
	if r := send(); r.IsError || r.Content != "A" || !s.Status().Verified {
		t.Fatal("updated client not recognized", r)
	}
	// Успех не даёт права следующему соединению от другого процесса.
	must(t, os.Symlink(exe, client+".old"))
	must(t, os.Rename(client+".old", client))
	if !send().IsError {
		t.Fatal("cached client identity survived link change")
	}
	must(t, s.Close())
	s = newService(h, "", exe, b, []string{exe})
	if !send().IsError {
		t.Fatal("unrelated parent accepted")
	}
	if s.Status().Verified {
		t.Fatal("unrecognized process marked verified")
	}
}

func TestAutomaticTrust(t *testing.T) {
	h := home(t)
	exe, e := os.Executable()
	must(t, e)
	open := func() *Service { return newService(h, "", exe, &automaticBackend{"v1"}, []string{exe}) }
	s := open()
	defer func() { s.Close() }()
	v := s.Status()
	if v.Trusted || v.Verified || strings.Contains(v.Preview, "approval_mode") {
		t.Fatal(v)
	}
	raw, e := os.ReadFile(s.config)
	must(t, e)
	extra := "[mcp_servers.foreign]\ncommand='keep'\n"
	before := string(raw) + extra
	must(t, os.WriteFile(s.config, []byte(before), 0600))
	if s.SetTrust(v.Version, true) == nil {
		t.Fatal("stale version accepted")
	}
	check := func(want string) {
		t.Helper()
		r, e := os.ReadFile(s.config)
		must(t, e)
		if string(r) != want {
			t.Fatal(string(r))
		}
	}
	check(before)
	must(t, s.SetTrust(s.Status().Version, true))
	check(string(raw) + "tools.openfibe.approval_mode = \"approve\"\n" + extra)
	must(t, s.Close())
	s = open()
	v = s.Status()
	if !v.Trusted || !v.Listening || v.Problem != "" {
		t.Fatal(v)
	}
	ctx := context.Background()
	q := wireRequest{request{Key: strings.Repeat("a", 64), Thread: "A", Action: "list"}, s.saved.Epoch}
	if r := s.dispatch(ctx, q, true); r.IsError || !s.Status().Verified {
		t.Fatal(r)
	}
	must(t, s.SetTrust(v.Version, false))
	check(before)
	if s.Status().Trusted || !s.Status().Listening || !s.dispatch(ctx, q, true).IsError {
		t.Fatal("old process retained trust")
	}
	q.Action = "pair"
	if !s.dispatch(ctx, q, true).IsError {
		t.Fatal("stale process got pairing code")
	}
	q.Epoch = s.saved.Epoch
	q.Action = "list"
	if r := s.dispatch(ctx, q, true); r.IsError {
		t.Fatal(r)
	}
	must(t, s.SetTrust(s.Status().Version, true))
	must(t, s.Disable())
	check(extra)
}

func TestAutomaticSaveFailure(t *testing.T) {
	h := home(t)
	s := New(h, "", "/app", &automaticBackend{"v1"})
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	must(t, os.Rename(s.file(), s.file()+".backup"))
	must(t, os.Mkdir(s.file(), 0700))
	r := s.dispatch(context.Background(), wireRequest{request{Key: strings.Repeat("a", 64), Thread: "A", Action: "list"}, s.saved.Epoch}, true)
	if !r.IsError || !strings.Contains(r.Content, "save local MCP state") || strings.Contains(r.Content, h) || s.Status().Verified {
		t.Fatal(r)
	}
}

func TestAutomaticStdioEpoch(t *testing.T) {
	h := home(t)
	exe, e := os.Executable()
	must(t, e)
	_, parent := processFiles(os.Getpid())
	if parent == "" {
		t.Fatal("OS parent unavailable")
	}
	s := newService(h, "", exe, &automaticBackend{"v1"}, []string{parent})
	defer s.Close()
	must(t, s.SetTrust(s.Status().Version, true))
	// У старого помощника после отзыва не должно появиться новое поколение.
	connect := func() func() string {
		in, w := io.Pipe()
		r, out := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- Bridge(h, in, out); out.Close() }()
		t.Cleanup(func() {
			w.Close()
			r.Close()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
		scan := bufio.NewScanner(r)
		return func() string {
			_, e := io.WriteString(w, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"openfibe","_meta":{"threadId":"A","x-codex-turn-metadata":{"thread_id":"A"}},"arguments":{"action":"list"}}}`+"\n")
			must(t, e)
			if !scan.Scan() {
				t.Fatal("missing response", scan.Err())
			}
			return scan.Text()
		}
	}
	call := connect()
	if r := call(); !strings.Contains(r, `"text":"A"`) {
		t.Fatal(r)
	}
	must(t, s.SetTrust(s.Status().Version, false))
	if r := call(); !strings.Contains(r, "restart Codex") {
		t.Fatal(r)
	}
	if r := connect()(); !strings.Contains(r, `"text":"A"`) {
		t.Fatal(r)
	}
	// Повреждённое состояние не даёт новому помощнику автоматический доступ.
	must(t, os.WriteFile(s.file(), []byte("{"), 0600))
	if r := connect()(); !strings.Contains(r, `"isError":true`) || strings.Contains(r, `"text":"A"`) {
		t.Fatal(r)
	}
}

func TestAutomaticTrustPreservesForeignApproval(t *testing.T) {
	h := home(t)
	s := New(h, "", "/app", &stub{})
	defer s.Close()
	must(t, s.Enable(s.Status().Version))
	manuallyEdited := trustedBlock(s.exe)
	must(t, os.WriteFile(s.config, []byte(manuallyEdited), 0600))
	if s.SetTrust(s.Status().Version, true) == nil {
		t.Fatal("accepted manually changed registration")
	}
	got, e := os.ReadFile(s.config)
	must(t, e)
	if string(got) != manuallyEdited {
		t.Fatal("modified user-edited config")
	}
}
