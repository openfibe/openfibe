package codex_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
)

// Клиент codex app-server (change codex-subscription 4.2, 4.3, 5.1).

type appRun struct {
	res     codex.TurnResult
	err     error
	events  []codex.Event
	session string
	dir     string
}

func (r appRun) kinds() []codex.EventKind {
	var out []codex.EventKind
	for _, e := range r.events {
		if len(out) == 0 || out[len(out)-1] != e.Kind {
			out = append(out, e.Kind)
		}
	}
	return out
}

func (r appRun) find(method string) []codextest.Request {
	return slices.DeleteFunc(codextest.Requests(r.dir), func(q codextest.Request) bool { return q.Method != method })
}

func runApp(t *testing.T, app codextest.App, change func(*codex.TurnOptions)) appRun {
	t.Helper()
	bin := codextest.Install(t, codextest.Script{App: app})
	srv, err := mcpserve.Start([]mcpserve.Tool{{Name: "read_file", InputSchema: json.RawMessage(`{}`)}},
		func(_ context.Context, c mcpserve.Call) mcpserve.Result {
			return mcpserve.Result{Content: c.Name + " " + c.ToolUseID}
		})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	r := appRun{dir: codextest.Dir()}
	o := codex.TurnOptions{Program: bin, Dir: t.TempDir(), System: "правила", Text: "привет", Tools: srv,
		OnStart: func(id string) { r.session = id }, OnEvent: func(e codex.Event) { r.events = append(r.events, e) }}
	if change != nil {
		change(&o)
	}
	r.res, r.err = codex.RunTurn(t.Context(), o)
	return r
}

func oneReply(text string) []codextest.Turn {
	return []codextest.Turn{{Replies: []codextest.Reply{{Text: text}}}}
}

func TestTurnEvents(t *testing.T) {
	long := strings.Repeat("длинное сообщение ", 20000) // больше канала ввода
	r := runApp(t, codextest.App{Ask: true, Turns: []codextest.Turn{{Retry: "stream lost", Window: 258400, Replies: []codextest.Reply{
		{Thinking: "думаю", Text: "Читаю.", Calls: []codextest.AppCall{{ID: "exec-1", Name: "read_file", Args: `{"path":"a"}`}}},
		{Text: "Готово."},
	}}}}, func(o *codex.TurnOptions) { o.Text, o.Model, o.Images = long, "gpt-6", []string{"/tmp/x.png"} })
	if r.err != nil || !r.res.Done || r.res.Fail != "" {
		t.Fatalf("%+v, %v", r.res, r.err)
	}
	want := []codex.EventKind{codex.EventThinking, codex.EventText, codex.EventReply, codex.EventUsage, codex.EventCall, codex.EventCallDone,
		codex.EventText, codex.EventReply, codex.EventUsage}
	if got := r.kinds(); !slices.Equal(got, want) {
		t.Errorf("события %q", got)
	}
	for _, e := range r.events {
		switch e.Kind {
		case codex.EventCall:
			if e.Item != "exec-1" || e.Name != "read_file" || string(e.Input) != `{"path":"a"}` {
				t.Errorf("вызов %+v", e)
			}
		case codex.EventCallDone:
			if e.Text != "read_file exec-1" || e.IsError {
				t.Errorf("итог вызова %+v", e)
			}
		case codex.EventUsage:
			if e.InputTokens != 4000 || e.CachedTokens != 80000 || e.OutputTokens != 1000 || e.Window != 258400 {
				t.Errorf("учёт %+v", e)
			}
		}
	}
	if r.session != "thread-0" {
		t.Errorf("сессия %q", r.session)
	}
	// Запрос сервера отклонён, ход не завис.
	if got := r.find("response"); len(got) != 1 || !got[0].Error {
		t.Errorf("ответ на запрос сервера: %+v", got)
	}
	var turn struct {
		Input []struct{ Type, Text, Path string }
	}
	_ = json.Unmarshal(r.find("turn/start")[0].Params, &turn)
	if len(turn.Input) != 2 || turn.Input[0].Text != long || turn.Input[1].Type != "localImage" || turn.Input[1].Path != "/tmp/x.png" {
		t.Errorf("вход хода не тот (%d частей)", len(turn.Input))
	}
}

func TestTurnPermissions(t *testing.T) {
	for _, resume := range []string{"", "thread-0"} {
		method := "thread/start"
		if resume != "" {
			method = "thread/resume"
		}
		for _, tc := range []struct{ name, sandbox, policy, wantErr string }{
			{"confirmed", "readOnly", "on-request", ""},
			{"missing sandbox", "", "on-request", "did not confirm"},
			{"missing policy", "readOnly", "", "did not confirm"},
			{"wrong sandbox", "workspaceWrite", "on-request", "did not confirm"},
			{"wrong policy", "readOnly", "never", "did not confirm"},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				r := runApp(t, codextest.App{SandboxType: tc.sandbox, ApprovalPolicy: tc.policy, Turns: oneReply("ok")}, func(o *codex.TurnOptions) {
					o.Resume, o.Sandbox, o.ApprovalPolicy = resume, "read-only", "on-request"
				})
				if tc.wantErr != "" {
					if r.err == nil || !strings.Contains(r.err.Error(), tc.wantErr) || len(r.find("turn/start")) != 0 {
						t.Fatalf("ожидался отказ до хода: %v", r.err)
					}
					return
				}
				if r.err != nil {
					t.Fatal(r.err)
				}
				var p struct {
					Sandbox, ApprovalPolicy string
					Config                  map[string]any
				}
				if err := json.Unmarshal(r.find(method)[0].Params, &p); err != nil {
					t.Fatal(err)
				}
				if p.Sandbox != "read-only" || p.ApprovalPolicy != "on-request" || p.Config["approval_policy"] != p.ApprovalPolicy {
					t.Fatal("параметры прав не согласованы")
				}
			})
		}
	}
	for _, pair := range [][2]string{{"workspace-write", ""}, {"", "always"}} {
		r := runApp(t, codextest.App{}, func(o *codex.TurnOptions) { o.Sandbox, o.ApprovalPolicy = pair[0], pair[1] })
		if r.err == nil || !strings.Contains(r.err.Error(), "unsupported native permissions") || len(r.find("thread/start")) != 0 {
			t.Fatalf("права %v: %v", pair, r.err)
		}
	}
}

// Сценарии «MCP-сервер пользователя в диалоге», «Настройка способа входа», «Ключ в окружении».
func TestTurnSettings(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-one")
	r := runApp(t, codextest.App{Servers: []string{"jira", "openfibe_remote", "node_repl"}, Turns: oneReply("ок")}, nil)
	if r.err != nil {
		t.Fatal(r.err)
	}
	raw := r.find("thread/start")[0].Params
	var p struct {
		Cwd, Sandbox, ApprovalPolicy, ModelProvider, DeveloperInstructions string
		Model                                                              *string
		Config                                                             map[string]any
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.Sandbox != "read-only" || p.ApprovalPolicy != "never" || p.ModelProvider != "openai" || p.DeveloperInstructions != "правила" || p.Model != nil {
		t.Errorf("%s", raw)
	}
	for key, want := range map[string]any{
		"mcp_servers.openfibe_remote.enabled": false, "mcp_servers.jira.enabled": false, "mcp_servers.node_repl.enabled": false, "mcp_servers.fibe.required": true,
		"features.shell_tool": false, "features.hooks": false, "web_search": "disabled", "project_doc_max_bytes": 0.0,
	} {
		if p.Config[key] != want {
			t.Errorf("%s = %v", key, p.Config[key])
		}
	}
	// Сценарий «Настройки репозитория в диалоге»: проект объявлен недоверенным, а
	// серверы читаются без его настроек — иначе сессия не начнётся.
	projects, _ := p.Config["projects"].(map[string]any)
	for dir := p.Cwd; ; dir = filepath.Dir(dir) {
		if x, _ := projects[dir].(map[string]any); x["trust_level"] != "untrusted" {
			t.Errorf("каталог %s доверен: %v", dir, projects)
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	if real, err := filepath.EvalSymlinks(p.Cwd); err != nil || projects[real] == nil {
		t.Errorf("нет настоящего пути %s: %v", real, err)
	}
	if q := r.find("config/read"); len(q) != 1 || strings.Contains(string(q[0].Params), "cwd") {
		t.Errorf("чтение настроек: %+v", q)
	}
	if n, ok := p.Config["notify"].([]any); !ok || len(n) != 0 {
		t.Errorf("программа уведомлений пользователя не выключена: %v", p.Config["notify"])
	}
	l, _ := codextest.AppLaunch(t)
	if real, _ := filepath.EvalSymlinks(p.Cwd); l.Dir == p.Cwd || l.Dir == real {
		t.Errorf("процесс запущен в каталоге проекта %q", l.Dir)
	}
	env := strings.Join(l.Env, "\n")
	if strings.Contains(string(raw), "forced_login_method") || strings.Contains(env, "sk-one") {
		t.Error("способ входа или ключ попали в codex")
	}
	for _, kv := range l.Env {
		if v, ok := strings.CutPrefix(kv, "FIBE_MCP_TOKEN="); ok && strings.Contains(string(raw), v) {
			t.Error("токен в параметрах сессии")
		}
	}
}

// Ход не начинается: вход, настройки, старая версия.
func TestTurnRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		app  codextest.App
		want string
	}{
		{"нет входа", codextest.App{Account: `{"account":null,"requiresOpenaiAuth":true}`}, "codex is not signed in, run codex login"},
		{"ключ API", codextest.App{Account: `{"account":{"type":"apiKey"}}`}, "codex is signed in with an API key"},
		{"Bedrock", codextest.App{Account: `{"account":{"type":"amazonBedrock"}}`}, "codex is not signed in with ChatGPT, run codex login"},
		{"настройки не читаются", codextest.App{ConfigError: true}, "read codex settings"},
		{"настройки молчат", codextest.App{ConfigHangs: true}, "read codex settings"},
		{"чужое имя fibe", codextest.App{Servers: []string{"fibe"}}, "read codex settings"},
		{"имя с точкой", codextest.App{Servers: []string{"a.b"}}, "read codex settings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := runApp(t, tc.app, nil)
			if r.err == nil || !strings.Contains(r.err.Error(), tc.want) {
				t.Fatalf("err = %v", r.err)
			}
			if len(r.find("turn/start")) != 0 || r.session != "" {
				t.Error("модель вызвана")
			}
		})
	}
}

func TestTurnOutcome(t *testing.T) {
	r := runApp(t, codextest.App{Turns: []codextest.Turn{{Fail: "You've hit your usage limit."}}}, nil)
	if r.err != nil || !r.res.Done || r.res.Fail != "You've hit your usage limit." {
		t.Errorf("лимит: %+v, %v", r.res, r.err)
	}
	r = runApp(t, codextest.App{Turns: []codextest.Turn{{Replies: []codextest.Reply{{Text: "а", Exit: 3}}}}}, nil)
	if r.err != nil || r.res.Done || !strings.Contains(r.res.Stderr, "fake codex died") {
		t.Errorf("процесс упал: %+v, %v", r.res, r.err)
	}
	// Причина сбоя видна пользователю и остаётся в истории: токена в ней нет.
	r = runApp(t, codextest.App{Turns: []codextest.Turn{{Fail: "bad header Bearer $TOKEN"}}}, nil)
	if r.err != nil || r.res.Fail != "bad header Bearer ***" {
		t.Errorf("токен в причине: %+v, %v", r.res, r.err)
	}
	for _, kind := range []string{"commandExecution", "fileChange"} {
		start := time.Now()
		r = runApp(t, codextest.App{Turns: []codextest.Turn{{Replies: []codextest.Reply{{Own: kind}}}}}, nil)
		if r.err == nil || !strings.Contains(r.err.Error(), kind) || time.Since(start) > 30*time.Second {
			t.Errorf("%s: %+v, %v", kind, r.res, r.err)
		}
	}
}

func TestTurnResume(t *testing.T) {
	r := runApp(t, codextest.App{Turns: oneReply("ок")}, func(o *codex.TurnOptions) { o.Resume = "old" })
	if r.err != nil || r.session != "old" || len(r.find("thread/start")) != 0 {
		t.Errorf("%+v", r)
	}
	r = runApp(t, codextest.App{NoResume: true}, func(o *codex.TurnOptions) { o.Resume = "old" })
	if !errors.Is(r.err, codex.ErrNoSession) || r.session != "" {
		t.Errorf("%v", r.err)
	}
}

func TestTurnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	bin := codextest.Install(t, codextest.Script{App: codextest.App{Turns: []codextest.Turn{{Replies: []codextest.Reply{{Text: "начало конец", Hang: true}}}}}})
	_, err := codex.RunTurn(ctx, codex.TurnOptions{Program: bin, Dir: t.TempDir(), Text: "x", OnEvent: func(e codex.Event) {
		if e.Kind == codex.EventText {
			cancel()
		}
	}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	// Ход без инструментов сессии на диске не оставляет.
	for _, q := range codextest.Requests(codextest.Dir()) {
		if q.Method == "thread/start" && (!strings.Contains(string(q.Params), `"ephemeral":true`) || strings.Contains(string(q.Params), "mcp_servers.fibe")) {
			t.Errorf("%s", q.Params)
		}
	}
}

// Сценарий «Скрытые модели»; почта наружу не выходит, модель не вызывается.
func TestModels(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{App: codextest.App{Models: `{"data":[
		{"model":"gpt-6","displayName":"GPT-6","hidden":false,"isDefault":true},
		{"model":"old","displayName":"Old","hidden":true,"isDefault":false},
		{"model":"gpt-6","displayName":"GPT-6","hidden":false,"isDefault":true}],"nextCursor":null}`}})
	got, err := codex.Models(t.Context(), bin)
	if err != nil || !reflect.DeepEqual(got, []codex.Model{{ID: "gpt-6", Name: "GPT-6", Default: true}}) {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, q := range codextest.Requests(codextest.Dir()) {
		if strings.HasPrefix(q.Method, "thread/") || strings.HasPrefix(q.Method, "turn/") {
			t.Errorf("запрос %s", q.Method)
		}
	}
	bin = codextest.Install(t, codextest.Script{App: codextest.App{Account: `{"account":null}`}})
	if _, err := codex.Models(t.Context(), bin); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("err = %v", err)
	}
}
