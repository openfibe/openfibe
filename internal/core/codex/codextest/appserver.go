package codextest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// App — поведение поддельного codex app-server; n-й ход диалога играет Turns[n]
// независимо от того, в каком процессе он идёт.
type App struct {
	SandboxType, ApprovalPolicy string
	Account                     string   // ответ account/read; "" — вход по подписке
	Servers                     []string // MCP-серверы из конфига пользователя
	ConfigError                 bool
	ConfigHangs                 bool
	NoResume                    bool // прежняя сессия не находится
	Models                      string
	Ask                         bool // прислать клиенту запрос разрешения перед ходом
	ReadImages                  bool // прочитать картинки сообщения: запрос image в Requests
	Turns                       []Turn
}

// Turn — ответы модели одного хода.
type Turn struct {
	Replies []Reply
	Fail    string // ход кончается сбоем с этим текстом; $TOKEN — токен инструментов
	Retry   string // сообщение об ошибке с повтором в начале хода
	Window  int    // окно модели; 0 — 200000
}

// Reply — один ответ модели (один запрос к API).
type Reply struct {
	Thinking string
	Text     string
	Calls    []AppCall
	Own      string // вид элемента, который codex исполнил сам
	Hang     bool   // ждать снятия посреди ответа
	Exit     int    // выйти с этим кодом, не закончив ход
	// Direct — вызовы приходят до учёта токенов, как у моделей без исполнителя кода.
	Direct   bool
	Parallel bool // все вызовы ответа идут одновременно
}

// AppCall — вызов инструмента OpenFibe.
type AppCall struct {
	ID, Name, Args       string
	After                time.Duration // пауза перед вызовом
	WaitFile, CancelFile string
	GiveUp               time.Duration // не ждать ответа дольше; 0 — ждать
}

// Request — запрос клиента к app-server.
type Request struct {
	Run    int // номер процесса
	Method string
	Params json.RawMessage
	Error  bool // это ответ-отказ на запрос сервера
}

// Requests — всё, что клиент прислал app-server, по порядку.
func Requests(dir string) []Request {
	data, _ := os.ReadFile(filepath.Join(dir, "app.jsonl"))
	var out []Request
	for _, line := range bytes.Split(data, []byte("\n")) {
		var r Request
		if json.Unmarshal(line, &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

// Answers — ответы инструментов по номеру вызова.
func Answers(dir string) map[string]Answer {
	out := map[string]Answer{}
	for _, r := range Requests(dir) {
		if id, ok := strings.CutPrefix(r.Method, "answer "); ok {
			var a Answer
			_ = json.Unmarshal(r.Params, &a)
			out[id] = a
		}
	}
	return out
}

type appServer struct {
	App
	log string
	run int
	out *bufio.Writer
	in  *bufio.Scanner
	mcp mcp
	mu  sync.Mutex // журнал и вывод при одновременных вызовах
}

func (s Script) app() {
	a := &appServer{App: s.App, log: filepath.Join(s.Dir, "app.jsonl"), out: bufio.NewWriter(os.Stdout), in: bufio.NewScanner(os.Stdin)}
	a.in.Buffer(nil, 64<<20)
	turns := 0
	for _, r := range Requests(s.Dir) {
		switch r.Method {
		case "initialize":
			a.run++
		case "turn/start":
			turns++
		}
	}
	save(filepath.Join(s.Dir, "app-launch.json"), Launch{Args: os.Args[1:], Dir: workDir(), Env: os.Environ()})
	for a.in.Scan() {
		var msg struct {
			ID     *int
			Method string
			Params json.RawMessage
			Error  json.RawMessage
		}
		if json.Unmarshal(a.in.Bytes(), &msg) != nil {
			continue
		}
		if msg.Method == "" {
			continue
		}
		a.note(Request{Method: msg.Method, Params: msg.Params})
		if msg.ID == nil {
			continue
		}
		id := *msg.ID
		switch msg.Method {
		case "initialize":
			a.reply(id, `{"userAgent":"fake"}`)
		case "account/read":
			if a.Account == "" {
				a.Account = `{"account":{"type":"chatgpt","email":"someone@example.com","planType":"plus"},"requiresOpenaiAuth":true}`
			}
			a.reply(id, a.Account)
		case "config/read":
			switch {
			case a.ConfigHangs:
				time.Sleep(time.Minute)
			case a.ConfigError:
				a.refuse(id, "config is broken")
			default:
				servers := map[string]any{}
				for _, n := range a.Servers {
					servers[n] = map[string]any{"command": "run-" + n}
				}
				raw, _ := json.Marshal(map[string]any{"config": map[string]any{"mcp_servers": servers}})
				a.reply(id, string(raw))
			}
		case "model/list":
			a.reply(id, a.Models)
		case "thread/start", "thread/resume":
			var p struct {
				ThreadID string
				Config   map[string]json.RawMessage
			}
			_ = json.Unmarshal(msg.Params, &p)
			if msg.Method == "thread/resume" && a.NoResume {
				a.refuse(id, "no rollout found for thread id "+p.ThreadID)
				continue
			}
			if p.ThreadID == "" {
				p.ThreadID = fmt.Sprintf("thread-%d", a.run)
			}
			_ = json.Unmarshal(p.Config["mcp_servers.fibe.url"], &a.mcp.url)
			var name string
			_ = json.Unmarshal(p.Config["mcp_servers.fibe.bearer_token_env_var"], &name)
			a.mcp.token = os.Getenv(name)
			a.reply(id, fmt.Sprintf(`{"thread":{"id":%q},"model":"fake","sandbox":{"type":%q},"approvalPolicy":%q}`, p.ThreadID, a.SandboxType, a.ApprovalPolicy))
		case "turn/start":
			a.reply(id, `{"turn":{"id":"turn","status":"inProgress"}}`)
			if a.ReadImages {
				a.images(msg.Params)
			}
			if turns >= len(a.Turns) {
				fail(fmt.Errorf("no script for turn %d", turns))
			}
			a.play(a.Turns[turns])
			turns++
		default:
			a.refuse(id, "unknown method "+msg.Method)
		}
	}
	os.Exit(0)
}

func (a *appServer) images(params json.RawMessage) {
	var p struct{ Input []struct{ Type, Path string } }
	_ = json.Unmarshal(params, &p)
	for _, x := range p.Input {
		if x.Type != "localImage" {
			continue
		}
		data, err := os.ReadFile(x.Path)
		if err != nil {
			fail(err)
		}
		raw, _ := json.Marshal(data)
		a.note(Request{Method: "image", Params: raw})
	}
}

func (a *appServer) play(t Turn) {
	if t.Window == 0 {
		t.Window = 200000
	}
	if a.Ask {
		a.send(`{"id":900,"method":"item/commandExecution/requestApproval","params":{}}`)
		if a.in.Scan() {
			var msg struct{ Error json.RawMessage }
			_ = json.Unmarshal(a.in.Bytes(), &msg)
			a.note(Request{Method: "response", Error: msg.Error != nil})
		}
	}
	a.notify("some/newNotification", `{}`)
	if t.Retry != "" {
		a.notify("error", fmt.Sprintf(`{"error":{"message":%s},"willRetry":true}`, js(t.Retry)))
	}
	for n, r := range t.Replies {
		id := fmt.Sprintf("msg_%d_%d", a.run, n)
		if r.Thinking != "" {
			a.notify("item/reasoning/summaryTextDelta", fmt.Sprintf(`{"itemId":"rs%s","delta":%s}`, id, js(r.Thinking)))
			a.notify("item/completed", fmt.Sprintf(`{"item":{"type":"reasoning","id":"rs%s"}}`, id))
		}
		if r.Text != "" {
			text := []rune(r.Text)
			half := len(text) / 2
			a.notify("item/started", fmt.Sprintf(`{"item":{"type":"agentMessage","id":%q,"text":""}}`, id))
			a.notify("item/agentMessage/delta", fmt.Sprintf(`{"itemId":%q,"delta":%s}`, id, js(string(text[:half]))))
			if r.Hang {
				time.Sleep(time.Minute)
			}
			a.notify("item/agentMessage/delta", fmt.Sprintf(`{"itemId":%q,"delta":%s}`, id, js(string(text[half:]))))
			a.notify("item/completed", fmt.Sprintf(`{"item":{"type":"agentMessage","id":%q,"text":%s}}`, id, js(r.Text)))
		}
		if r.Own != "" {
			a.notify("item/started", fmt.Sprintf(`{"item":{"type":%q,"id":"own"}}`, r.Own))
			time.Sleep(time.Minute)
		}
		if r.Exit != 0 {
			fmt.Fprintln(os.Stderr, "fake codex died")
			os.Exit(r.Exit)
		}
		usage := func() {
			a.notify("thread/tokenUsage/updated", fmt.Sprintf(`{"tokenUsage":{"total":{"inputTokens":999999,"cachedInputTokens":0,"outputTokens":9999},"last":{"inputTokens":84000,"cachedInputTokens":80000,"outputTokens":1000},"modelContextWindow":%d}}`, t.Window))
		}
		if !r.Direct {
			usage()
		}
		started := func(c AppCall) { a.notify("item/started", item(c, "inProgress", "")) }
		if r.Parallel {
			for _, c := range r.Calls {
				started(c)
			}
		}
		var wg sync.WaitGroup
		for _, c := range r.Calls {
			if r.Parallel {
				wg.Add(1)
				go func() { defer wg.Done(); a.call(c) }()
				continue
			}
			started(c)
			if r.Direct {
				usage()
				r.Direct = false
			}
			a.call(c)
		}
		wg.Wait()
	}
	if t.Fail = strings.ReplaceAll(t.Fail, "$TOKEN", a.mcp.token); t.Fail != "" {
		a.notify("error", fmt.Sprintf(`{"error":{"message":%s},"willRetry":false}`, js(t.Fail)))
		a.notify("turn/completed", fmt.Sprintf(`{"turn":{"id":"turn","status":"failed","error":{"message":%s}}}`, js(t.Fail)))
		return
	}
	a.notify("turn/completed", `{"turn":{"id":"turn","status":"completed","error":null}}`)
}

func item(c AppCall, status, rest string) string {
	return fmt.Sprintf(`{"item":{"type":"mcpToolCall","id":%q,"server":"fibe","tool":%q,"arguments":%s,"status":%q%s}}`, c.ID, c.Name, c.Args, status, rest)
}

// call зовёт инструмент и сообщает итог вызова.
func (a *appServer) call(c AppCall) {
	var res struct {
		Content []struct{ Type, Text, MimeType, Data string }
		IsError bool
	}
	time.Sleep(c.After)
	if c.WaitFile != "" {
		waitSignal(context.Background(), c.WaitFile)
	}
	ctx := context.Background()
	if c.GiveUp > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.GiveUp)
		defer cancel()
	}
	if c.CancelFile != "" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		go func() { waitSignal(ctx, c.CancelFile); cancel() }()
	}
	ans := Answer{}
	params := map[string]any{"name": c.Name, "arguments": json.RawMessage(c.Args), "_meta": map[string]string{"callId": c.ID}}
	if err := a.mcp.post(ctx, "tools/call", params, &res); err != nil {
		ans = Answer{Text: err.Error(), IsError: true}
	}
	for _, x := range res.Content {
		if x.Type == "image" {
			ans.Text += "[image " + x.MimeType + "]"
		}
		ans.Text += x.Text
	}
	ans.IsError = ans.IsError || res.IsError
	raw, _ := json.Marshal(ans)
	a.note(Request{Method: "answer " + c.ID, Params: raw})
	if ctx.Err() != nil {
		a.notify("item/completed", item(c, "failed", `,"error":{"message":"timed out awaiting tools/call"}`))
		return
	}
	a.notify("item/completed", item(c, "completed", fmt.Sprintf(`,"result":{"content":[{"type":"text","text":%s}]}`, js(ans.Text))))
}

func (a *appServer) note(r Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r.Run = a.run
	f, err := os.OpenFile(a.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		fail(err)
	}
	defer func() { _ = f.Close() }()
	_ = json.NewEncoder(f).Encode(r)
}

func (a *appServer) send(line string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, _ = a.out.WriteString(line + "\n")
	_ = a.out.Flush()
}
func (a *appServer) reply(id int, result string) {
	var one bytes.Buffer // ответ — одной строкой
	if err := json.Compact(&one, []byte(result)); err != nil {
		fail(err)
	}
	result = one.String()
	a.send(fmt.Sprintf(`{"id":%d,"result":%s}`, id, result))
}
func (a *appServer) refuse(id int, text string) {
	a.send(fmt.Sprintf(`{"id":%d,"error":{"code":-32600,"message":%s}}`, id, js(text)))
}
func (a *appServer) notify(method, params string) {
	a.send(fmt.Sprintf(`{"method":%q,"params":%s}`, method, params))
}

func js(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

// Сигнал между тестом и дочерним процессом.
func waitSignal(ctx context.Context, path string) {
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
