package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"github.com/openfibe/openfibe/internal/core/proc"
)

// Сроки ответов app-server: настройки он читает с диска, а сессию начинает вместе
// с MCP-сервером и может обратиться к сервису.
const (
	setupTimeout = 10 * time.Second
	startTimeout = 2 * time.Minute
	quitGrace    = 5 * time.Second // сколько ждать выхода после закрытия ввода
)

// ErrNoSession — продолжить прежнюю сессию codex не удалось.
var ErrNoSession = errors.New("the codex session was not found")

// TurnOptions — один ход диалога на codex app-server.
type TurnOptions struct {
	Effort                  string
	OutputSchema            json.RawMessage // обязательное ревью без инструментов
	Sandbox, ApprovalPolicy string
	Program                 string // поле program профиля
	Dir                     string
	Model                   string // "" — выбирает codex
	System                  string
	Resume                  string // прежняя сессия; "" — новая
	Text                    string
	Images                  []string // пути файлов
	// Tools — сервер инструментов; nil — ход без инструментов, сессия не сохраняется.
	Tools *mcpserve.Server
	// OnStart — сессия началась; OnEvent — события хода по порядку. Зовутся из
	// одной горутины.
	OnSend  func()
	OnStart func(session string)
	OnEvent func(Event)
}

// EventKind — вид события хода.
type EventKind string

const (
	EventText     EventKind = "text"      // часть текста ответа
	EventThinking EventKind = "thinking"  // часть размышлений
	EventReply    EventKind = "reply"     // текст ответа целиком
	EventCall     EventKind = "call"      // начат вызов инструмента
	EventCallDone EventKind = "call_done" // вызов закончен
	EventUsage    EventKind = "usage"     // закончен один запрос к модели
)

// Event — событие хода; заполнены поля своего вида.
type Event struct {
	Kind    EventKind
	Item    string // номер элемента; у вызова он же приходит в MCP-сервер
	Text    string
	Name    string
	Input   json.RawMessage
	IsError bool
	// Учёт последнего запроса: Input — без кэша.
	InputTokens, CachedTokens, OutputTokens, Window int
	UsageFields                                     executor.UsageFields
}

// TurnResult — итог хода; Fail — сбой с причиной от codex.
type TurnResult struct {
	Model  string // подтверждённая модель сессии
	Fail   string
	Stderr string // конец вывода ошибок, если итога нет
	Done   bool   // codex сообщил итог хода
}

// RunTurn ведёт один ход: процесс на ход, как у claude (design §6). Отмена ctx снимает
// всю группу процессов: такую сессию диалог не продолжает.
func RunTurn(ctx context.Context, o TurnOptions) (TurnResult, error) {
	c, err := dial(ctx, o.Program, o.Tools)
	if err != nil {
		return TurnResult{}, err
	}
	defer c.close()
	res, err := c.turn(o)
	out := c.close()
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	if errors.Is(err, errExited) {
		res.Stderr, err = out, nil
	}
	return res, err
}

func (c *client) turn(o TurnOptions) (TurnResult, error) {
	var res TurnResult
	if err := c.signedIn(); err != nil {
		return res, err
	}
	settings, err := c.settings(o.Dir, o.Tools)
	if err != nil {
		return res, err
	}
	policy := o.ApprovalPolicy
	if policy == "" {
		policy = "never"
	}
	sandboxMode := o.Sandbox
	if sandboxMode == "" {
		sandboxMode = "read-only"
	}
	if sandboxMode != "read-only" || (policy != "never" && policy != "on-request") {
		return res, errors.New("start codex session: unsupported native permissions")
	}
	// Общая изоляция задаёт never для роя. В чате approvalPolicy и config.approval_policy должны совпадать.
	settings["approval_policy"] = json.RawMessage(`"` + policy + `"`)
	params := map[string]any{"cwd": o.Dir, "sandbox": sandboxMode, "approvalPolicy": policy,
		"modelProvider": "openai", "config": settings, "developerInstructions": o.System}
	if o.Model != "" {
		params["model"] = o.Model
	}
	method := "thread/start"
	if o.Resume != "" {
		method = "thread/resume"
		params["threadId"], params["excludeTurns"] = o.Resume, true
	} else if o.Tools == nil {
		params["ephemeral"] = true
	}
	var started struct {
		Model          string
		Thread         struct{ ID string }
		Sandbox        struct{ Type string }
		ApprovalPolicy string
	}
	if err := c.call(startTimeout, method, params, &started); err != nil {
		var refused *rpcError
		if o.Resume != "" && errors.As(err, &refused) {
			return res, fmt.Errorf("%w: %w", ErrNoSession, err)
		}
		return res, fmt.Errorf("start codex session: %w", err)
	}
	// Протокол принимает read-only в запросе и возвращает readOnly в sandbox.type.
	badSandbox := (started.Sandbox.Type != "" || o.Sandbox != "") && started.Sandbox.Type != "readOnly"
	badPolicy := (started.ApprovalPolicy != "" || o.ApprovalPolicy != "") && started.ApprovalPolicy != policy
	if badSandbox || badPolicy {
		return res, errors.New("start codex session: installed codex did not confirm the requested sandbox or approval policy")
	}
	if started.Thread.ID == "" {
		return res, errors.New("start codex session: codex returned no session id")
	}
	res.Model = started.Model
	if len(o.OutputSchema) > 0 && (started.Model == "" || started.Model != o.Model) {
		return res, errors.New("codex did not confirm the requested model")
	}
	if o.OnStart != nil {
		o.OnStart(started.Thread.ID)
	}

	input := []map[string]string{}
	if o.Text != "" {
		input = append(input, map[string]string{"type": "text", "text": o.Text})
	}
	for _, path := range o.Images {
		input = append(input, map[string]string{"type": "localImage", "path": path})
	}
	// События могут прийти раньше ответа на запрос: их разбирает тот же цикл.
	c.onNote = func(n message) { c.event(n, o.OnEvent, &res) }
	if o.OnSend != nil {
		o.OnSend()
	}
	turnParams := map[string]any{"threadId": started.Thread.ID, "input": input}
	if o.Effort != "" {
		turnParams["effort"] = o.Effort
	}
	if len(o.OutputSchema) > 0 {
		turnParams["outputSchema"] = o.OutputSchema
	}
	if err := c.call(startTimeout, "turn/start", turnParams, nil); err != nil {
		return res, fmt.Errorf("start codex turn: %w", err)
	}
	for !res.Done && c.stop == nil {
		n, err := c.next(nil)
		if err != nil {
			return res, err
		}
		c.note(n)
	}
	return res, c.stop
}

// event переводит уведомление в событие хода; незнакомое пропускается.
func (c *client) event(n message, emit func(Event), res *TurnResult) {
	var p struct {
		ItemID string
		Delta  string
		Item   struct {
			Type, ID, Text, Server, Tool, Status string
			Arguments                            json.RawMessage
			Result                               *struct{ Content []struct{ Text string } }
			Error                                *struct{ Message string }
		}
		TokenUsage struct {
			Last struct {
				InputTokens, CachedInputTokens, OutputTokens *int
			}
			ModelContextWindow int
		}
		Error     struct{ Message string }
		WillRetry bool
		Turn      struct {
			Status string
			Error  *struct{ Message string }
		}
	}
	if json.Unmarshal(n.Params, &p) != nil {
		return
	}
	if emit == nil {
		emit = func(Event) {}
	}
	it := p.Item
	switch n.Method {
	case "model/rerouted":
		res.Model = ""
	case "item/agentMessage/delta":
		emit(Event{Kind: EventText, Item: p.ItemID, Text: p.Delta})
	case "item/reasoning/summaryTextDelta":
		emit(Event{Kind: EventThinking, Item: p.ItemID, Text: p.Delta})
	case "item/started", "item/completed":
		done := n.Method == "item/completed"
		switch {
		case it.Type == "commandExecution" || it.Type == "fileChange":
			c.stop = errOwnTool{it.Type}
		case it.Type == "agentMessage" && done:
			emit(Event{Kind: EventReply, Item: it.ID, Text: it.Text})
		case it.Type == "mcpToolCall" && it.Server == mcpserve.Name && !done:
			emit(Event{Kind: EventCall, Item: it.ID, Name: it.Tool, Input: it.Arguments})
		case it.Type == "mcpToolCall" && it.Server == mcpserve.Name:
			ev := Event{Kind: EventCallDone, Item: it.ID, Name: it.Tool, IsError: it.Status == "failed" || it.Error != nil}
			if it.Error != nil {
				ev.Text = it.Error.Message
			} else if it.Result != nil {
				var texts []string
				for _, x := range it.Result.Content {
					texts = append(texts, x.Text)
				}
				ev.Text = strings.Join(texts, "\n")
			}
			emit(ev)
		}
	case "thread/tokenUsage/updated":
		u := p.TokenUsage.Last
		v := func(n *int) int {
			if n != nil {
				return *n
			}
			return 0
		}
		emit(Event{Kind: EventUsage, Item: p.ItemID, UsageFields: executor.UsageFields{InputTokens: u.InputTokens, CacheReadInputTokens: u.CachedInputTokens, OutputTokens: u.OutputTokens}, InputTokens: max(v(u.InputTokens)-v(u.CachedInputTokens), 0), CachedTokens: v(u.CachedInputTokens), OutputTokens: v(u.OutputTokens), Window: p.TokenUsage.ModelContextWindow})
	case "error":
		if !p.WillRetry { // перед повтором ошибка ходу не мешает
			c.lastError = p.Error.Message
		}
	case "turn/completed":
		res.Done = true
		if p.Turn.Status == "completed" {
			return
		}
		text := ""
		if p.Turn.Error != nil {
			text = p.Turn.Error.Message
		}
		res.Fail = firstNonEmpty(text, c.lastError, "the turn ended with status "+p.Turn.Status)
	}
}

// signedIn пропускает только вход через ChatGPT. Ответ наружу не выводится: в нём почта.
func (c *client) signedIn() error {
	var got struct{ Account *struct{ Type string } }
	if err := c.call(setupTimeout, "account/read", map[string]any{}, &got); err != nil {
		return fmt.Errorf("check codex sign-in: %w, run %s", err, c.where.login)
	}
	switch {
	case got.Account == nil:
		return fmt.Errorf("codex is not signed in, run %s", c.where.login)
	case got.Account.Type == "apiKey":
		return fmt.Errorf("codex is signed in with an API key, not a ChatGPT subscription, run %s", c.where.login)
	case got.Account.Type != "chatgpt":
		return fmt.Errorf("codex is not signed in with ChatGPT, run %s", c.where.login)
	}
	return nil
}

// serverName — имена MCP-серверов, которые можно подставить в ключ настройки.
var serverName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// settings — настройки сессии: свои и выключатели MCP-серверов пользователя. Конфиг
// пользователя app-server читает всегда, поэтому без списка серверов хода нет.
// Настройки проекта не читаются: сессия о них не знает (untrusted), а выключатель
// незнакомого сервера codex считает ошибкой.
func (c *client) settings(dir string, srv *mcpserve.Server) (map[string]json.RawMessage, error) {
	var got struct {
		Config struct {
			Servers map[string]json.RawMessage `json:"mcp_servers"`
		}
	}
	if err := c.call(setupTimeout, "config/read", map[string]any{}, &got); err != nil {
		return nil, fmt.Errorf("read codex settings: %w", err)
	}
	projects, err := untrusted(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{"notify": json.RawMessage("[]"), "projects": projects}
	all := isolation()
	for name := range got.Config.Servers {
		if name == mcpserve.Name || !serverName.MatchString(name) {
			return nil, fmt.Errorf("read codex settings: the MCP server %q of the user cannot be turned off for this chat, rename it", name)
		}
		all = append(all, setting{"mcp_servers." + name + ".enabled", "false"})
	}
	if srv != nil {
		all = append(all, serverSettings(srv.URL)...)
	}
	for _, kv := range all {
		out[kv.key] = json.RawMessage(kv.value) // эти значения TOML — они же JSON
	}
	return out, nil
}

// untrusted объявляет проект dir недоверенным на эту сессию: иначе в проекте, которому
// пользователь доверяет в самом codex, действовал бы .codex/config.toml репозитория.
// Доверие codex ищет у каталога и у корня репозитория, поэтому названы все каталоги
// выше, по обоим видам пути. Конфиг пользователя при этом не меняется.
func untrusted(dir string) (json.RawMessage, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve project path: %w", err)
	}
	level := map[string]string{"trust_level": "untrusted"}
	projects := map[string]map[string]string{}
	for _, d := range []string{dir, real} {
		for ; ; d = filepath.Dir(d) {
			projects[d] = level
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	raw, err := json.Marshal(projects)
	if err != nil {
		return nil, fmt.Errorf("encode codex settings: %w", err)
	}
	return raw, nil
}

// Model — модель из списка codex.
type Model struct {
	Efforts []string `json:",omitempty"`
	ID      string
	Name    string
	Default bool
}

// Models спрашивает у codex видимые модели; модель при этом не вызывается.
func Models(ctx context.Context, program string) ([]Model, error) {
	c, err := dial(ctx, program, nil)
	if err != nil {
		return nil, err
	}
	defer c.close()
	if err := c.signedIn(); err != nil {
		return nil, err
	}
	var out []Model
	cursor := ""
	for range 20 { // предел страниц: сервис мог бы возвращать одну и ту же
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Data []struct {
				Model, DisplayName        string
				SupportedReasoningEfforts []struct{ ReasoningEffort string }
				Hidden, IsDefault         bool
			}
			NextCursor string
		}
		if err := c.call(startTimeout, "model/list", params, &page); err != nil {
			return nil, fmt.Errorf("list codex models: %w", err)
		}
		for _, m := range page.Data {
			if m.Hidden || m.Model == "" || slices.ContainsFunc(out, func(x Model) bool { return x.ID == m.Model }) {
				continue
			}
			model := Model{ID: m.Model, Name: m.DisplayName, Default: m.IsDefault}
			for _, option := range m.SupportedReasoningEfforts {
				if v := option.ReasoningEffort; v != "" && !slices.Contains(model.Efforts, v) {
					model.Efforts = append(model.Efforts, v)
				}
			}
			out = append(out, model)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			break
		}
		cursor = page.NextCursor
	}
	return out, nil
}

// message — строка протокола: ответ (ID), уведомление (Method) или запрос сервера (оба).
type message struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  *rpcError
}

type rpcError struct{ Message string }

func (e *rpcError) Error() string { return e.Message }

// errExited — процесс codex вышел, не ответив.
var errExited = errors.New("codex stopped without an answer")

// client — разговор с одним процессом codex app-server; методы зовёт одна горутина.
type client struct {
	ctx       context.Context
	kill      context.CancelFunc
	where     location
	token     string
	in        *os.File
	queue     chan []byte // строки на отправку: пишет одна горутина, чтение их не ждёт
	msgs      chan message
	exited    chan struct{} // процесс вышел, stderr готов
	stderr    string
	once      sync.Once
	id        int
	onNote    func(message)
	lastError string
	stop      error // ход нельзя продолжать
}

// dial запускает codex app-server и здоровается с ним. Каталог запуска — не проект:
// его .codex/config.toml на сам процесс влиять не должен, каталог сессии — в её параметрах.
func dial(ctx context.Context, program string, srv *mcpserve.Server) (*client, error) {
	where, err := find(program, appDirs())
	if err != nil {
		return nil, err
	}
	token := ""
	if srv != nil {
		token = srv.Token
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("create codex input: %w", err)
	}
	pctx, kill := context.WithCancel(ctx)
	c := &client{ctx: ctx, kill: kill, where: where, token: token, in: w, queue: make(chan []byte, 64), msgs: make(chan message), exited: make(chan struct{})}
	out := &lines{each: func(line []byte) {
		// Токен инструментов не должен попасть ни в ответ, ни в причину сбоя.
		if token != "" {
			line = bytes.ReplaceAll(line, []byte(token), []byte("***"))
		}
		var m message
		if json.Unmarshal(line, &m) != nil {
			return
		}
		select {
		case c.msgs <- m:
		case <-pctx.Done():
		}
	}}
	go func() {
		for {
			select {
			case line := <-c.queue:
				if _, err := w.Write(line); err != nil { // процесс вышел: об этом скажет exited
					return
				}
			case <-pctx.Done():
				return
			}
		}
	}()
	go func() {
		defer close(c.exited)
		res, runErr := proc.RunPipe(pctx, os.TempDir(), appEnv(token), r, 0, out, where.path, "app-server")
		_ = r.Close() // запись в ввод вышедшего процесса больше не ждёт
		text := strings.TrimSpace(string(res.Stderr))
		if text == "" && runErr != nil {
			text = runErr.Error()
		}
		c.stderr = lastRunes(hideToken(text, token), 300)
	}()
	if err := c.call(setupTimeout, "initialize", map[string]any{"clientInfo": map[string]string{"name": "openfibe", "title": "OpenFibe", "version": "dev"}}, nil); err != nil {
		text := c.close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errExited) && text != "" {
			err = fmt.Errorf("%w: %s", err, text)
		}
		return nil, fmt.Errorf("start codex app-server: %w", err)
	}
	c.send(map[string]any{"method": "initialized"})
	return c, nil
}

// close заканчивает процесс: сам он выходит по концу ввода, иначе снимается.
func (c *client) close() string {
	c.once.Do(func() {
		_ = c.in.Close()
		if c.stop != nil {
			c.kill()
		}
		quit := time.AfterFunc(quitGrace, c.kill)
		defer quit.Stop()
		for {
			select {
			case <-c.msgs: // остаток вывода не держит процесс
			case <-c.exited:
				c.kill()
				return
			}
		}
	})
	return c.stderr
}

func (c *client) send(v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		return
	}
	select {
	case c.queue <- append(raw, '\n'):
	case <-c.exited:
	case <-c.ctx.Done():
	}
}

// call шлёт запрос и ждёт ответа не дольше timeout, по пути разбирая уведомления.
func (c *client) call(timeout time.Duration, method string, params, out any) error {
	c.id++
	want := fmt.Sprint(c.id)
	c.send(map[string]any{"id": c.id, "method": method, "params": params})
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		m, err := c.next(timer.C)
		if err != nil {
			if errors.Is(err, errSlow) {
				return fmt.Errorf("codex did not answer %s within %s", method, timeout)
			}
			return err
		}
		if m.Method != "" || string(m.ID) != want {
			c.note(m)
			continue
		}
		if m.Error != nil {
			return m.Error
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(m.Result, out); err != nil {
			return fmt.Errorf("read the codex answer to %s: %w", method, err)
		}
		return nil
	}
}

var errSlow = errors.New("no answer in time")

func (c *client) next(timeout <-chan time.Time) (message, error) {
	select {
	case m := <-c.msgs:
		return m, nil
	case <-c.exited:
		return message{}, errExited
	case <-c.ctx.Done():
		return message{}, c.ctx.Err()
	case <-timeout:
		return message{}, errSlow
	}
}

// note разбирает уведомление; запрос сервера отклоняется сразу: молчание подвесило бы ход.
func (c *client) note(m message) {
	switch {
	case m.Method != "" && len(m.ID) > 0 && string(m.ID) != "null":
		c.send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32601, "message": "not supported"}})
	case m.Method != "" && c.onNote != nil:
		c.onNote(m)
	}
}
