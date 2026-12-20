package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/run"
)

// agtExplorer — субагент теста: run отвечает за исполнителя.
type agtExplorer struct {
	mu      sync.Mutex
	asked   []executor.ExecRequest
	now     int
	most    int // больше всего одновременно
	run     func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
	started chan string // поручение начато; nil — не нужно
}

func (x *agtExplorer) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	x.mu.Lock()
	x.asked = append(x.asked, req)
	x.now++
	x.most = max(x.most, x.now)
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		defer x.mu.Unlock()
		x.now--
	}()
	if x.started != nil {
		x.started <- req.Prompt
	}
	return x.run(ctx, req)
}

func agtUse(x executor.Executor) func(*chat.Options) {
	return func(o *chat.Options) { o.Explorer = x }
}

// agtExplore — вызов explore: названия t1, t2…, поручения — prompts.
func agtExplore(id string, prompts ...string) string {
	var tasks []map[string]string
	for i, p := range prompts {
		tasks = append(tasks, map[string]string{"title": fmt.Sprintf("t%d", i+1), "prompt": p})
	}
	in, _ := json.Marshal(map[string]any{"tasks": tasks})
	return chtCall(id, "explore", string(in))
}

// agtResult — tool_result последнего сообщения запроса.
func agtResult(t *testing.T, r chtRequest) (text string, isError bool) {
	t.Helper()
	var b struct {
		Type    string `json:"type"`
		Content string `json:"content"`
		IsError bool   `json:"is_error"`
	}
	if err := json.Unmarshal(r.Messages[len(r.Messages)-1].Content[0], &b); err != nil || b.Type != "tool_result" {
		t.Fatalf("не результат инструмента: %s (%v)", r.last(), err)
	}
	return b.Content, b.IsError
}

func agtReceive(t *testing.T, ch <-chan string) string {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(chtWait):
		t.Fatal("субагент не начал работу")
		return ""
	}
}

func agtIsMain(a *chat.AgentState) bool { return a.ID == 0 && a.Role == chat.RoleOrchestrator }

// agtMain ждёт n-го подходящего состояния оркестратора.
func (e *chtEnv) agtMain(id string, n int, what string, match func(chat.AgentState) bool) chat.AgentState {
	e.t.Helper()
	return *e.wait(id, n, what, func(ev chat.Event) bool {
		return ev.Kind == chat.EventAgent && agtIsMain(ev.Agent) && match(*ev.Agent)
	}).Agent
}

// Сценарий «Параллельный поиск»: каждый ждёт, пока начнёт другой, первый отвечает последним.
func TestChatExploreInParallel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	both, second, step := make(chan struct{}), make(chan struct{}), make(chan struct{}, 2)
	x := &agtExplorer{started: make(chan string, 2)}
	x.run = func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		req.OnProgress(executor.AgentProgress{Tool: "grep", Target: "func", ContextUsed: 30, Window: 100, InputTokens: 25, OutputTokens: 5})
		step <- struct{}{}
		select {
		case <-both:
		case <-time.After(chtWait):
			return executor.ExecResult{}, errors.New("второй не начал")
		}
		if req.Prompt == "найди А" {
			<-second
		} else {
			defer close(second)
		}
		req.OnProgress(executor.AgentProgress{ContextUsed: 50, Window: 100, InputTokens: 40, OutputTokens: 10})
		return executor.ExecResult{ResultText: "ответ на: " + req.Prompt, RawOutput: []byte(`["сырой"]`), FullOutput: []byte(`["` + req.Prompt + `"]`),
			InputTokens: 40, OutputTokens: 10}, nil
	}
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "найди А", "найди Б")), chtText("нашёл")))
	e := chtNew(t, st, agtUse(x))
	id := e.create()
	e.must(e.svc.SetModel(ctx, id, "other"))
	e.send(id, "где это?")
	agtReceive(t, x.started)
	agtReceive(t, x.started)
	<-step
	<-step
	for _, a := range e.open(id).Agents[1:] {
		if a.Action != "grep func" || a.Context != (chat.ContextUse{Used: 30, Window: 100, Threshold: 70}) || a.InputTokens != 25 || a.OutputTokens != 5 {
			t.Errorf("субагент в работе: %+v", a)
		}
	}
	if got := e.open(id).Agents; len(got) != 3 || got[1].State != chat.AgentRunning || got[2].State != chat.AgentRunning ||
		got[0].State != chat.AgentRunning || got[0].Action != "explore" || got[0].Model != "other" || got[0].Title != "где это?" {
		t.Errorf("во время поиска: %+v", got)
	}
	close(both)
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	e.wait(id, 2, "итоги субагентов", func(ev chat.Event) bool {
		return ev.Kind == chat.EventAgent && ev.Agent.ID != 0 && ev.Agent.State == "done" && ev.Agent.Action == "" && ev.Agent.Result != ""
	})
	text, isErr := agtResult(t, st.all()[1])
	if want := "## t1\nответ на: найди А\n\n## t2\nответ на: найди Б"; text != want || isErr {
		t.Errorf("результат: %q, ошибка %v", text, isErr)
	}
	// Всегда бесплатная локальная модель, только чтение, свой контекст.
	for _, req := range x.asked {
		if req.Profile.Model != "qwen-test" || req.Mode != executor.ModeReadOnly || req.Timeout != 10*time.Minute || req.WorkDir != e.root ||
			!strings.Contains(req.SystemAppend, "only read") || strings.Contains(req.Prompt, "где это?") {
			t.Errorf("запрос субагента: %+v", req)
		}
	}
	e.restart() // записи хранятся с диалогом
	agents := e.open(id).Agents
	if len(agents) != 3 {
		t.Fatalf("агенты: %+v", agents)
	}
	for i, a := range agents[1:] {
		want := []string{"найди А", "найди Б"}[i]
		if a.Title != fmt.Sprintf("t%d", i+1) || a.Role != chat.RoleExplore || a.Turn != 1 || a.Model != "local" || a.Paid || a.State != "done" ||
			a.Result != "ответ на: "+want || a.InputTokens != 40 || a.OutputTokens != 10 || a.Context != (chat.ContextUse{Used: 50, Window: 100, Threshold: 70}) ||
			a.StartedAt.IsZero() || a.EndedAt.Before(a.StartedAt) {
			t.Errorf("субагент %d: %+v", i, a)
		}
		raw, err := e.svc.AgentTranscript(ctx, id, a.ID)
		if err != nil || string(raw) != `["`+want+`"]` {
			t.Errorf("транскрипт %d: %s, %v", i, raw, err)
		}
	}
	if m := agents[0]; m.State != "done" || m.Title != "где это?" || m.InputTokens != 34 || m.OutputTokens != 14 || m.Model != "other" {
		t.Errorf("оркестратор: %+v", m)
	}
	other := e.create()
	if _, err := e.svc.AgentTranscript(ctx, other, agents[1].ID); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("чужой транскрипт: %v", err)
	}
	e.must(e.svc.Delete(ctx, id))
	if left, err := e.store.Agents(ctx, id); err != nil || len(left) != 0 {
		t.Errorf("после удаления диалога: %+v, %v", left, err)
	}
}

// Сценарии «Запись субагентом» и «Текущее действие» — на настоящем исполнителе.
func TestChatExploreReadsOnly(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	n := 0
	var bodies []string
	replies := []string{
		chtCall("s1", "write_file", `{"path":"a.go","content":"взлом"}`) + "," + chtCall("s2", "terminal", `{"command":"touch new.txt"}`) + "," +
			chtCall("s3", "explore", `{"tasks":[]}`) + "," + chtCall("s4", "read_file", `{"path":"a.go"}`),
		chtCall("s5", "attempt_completion", `{"result":"a.go:1 — package a"}`),
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]json.RawMessage
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, string(body["tools"])+string(body["messages"]))
		_, _ = fmt.Fprintf(w, `{"id":"m","type":"message","role":"assistant","content":[%s],"stop_reason":"tool_use","usage":{"input_tokens":90,"output_tokens":10}}`, replies[min(n, 1)])
		n++
	}))
	defer local.Close()
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "что в a.go?")), chtText("ясно")))
	e := chtNew(t, st, nil)
	cfg, _ := e.config("")
	p := cfg.Profiles["local"]
	p.BaseURL, p.ContextWindow = local.URL, 1000
	cfg.Profiles["local"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	e.write("a.go", "package a\n")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "other"))
	e.send(id, "посмотри")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if text, isErr := agtResult(t, st.all()[1]); isErr || text != "## t1\na.go:1 — package a" {
		t.Errorf("результат: %q, %v", text, isErr)
	}
	if got := e.read("a.go"); got != "package a\n" {
		t.Errorf("файл изменён: %q", got)
	}
	if _, err := os.Stat(e.path("new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("команда исполнена: %v", err)
	}
	e.mu.Lock()
	asked := slices.ContainsFunc(e.events, func(ev chat.Event) bool { return ev.Kind == chat.EventPending })
	e.mu.Unlock()
	if asked {
		t.Error("субагент спросил пользователя")
	}
	for _, name := range []string{`"name":"write_file"`, `"name":"explore"`, `"name":"ask_user"`, `"name":"web_fetch"`, `"name":"web_search"`} {
		if i := strings.Index(bodies[0], name); i >= 0 {
			t.Errorf("субагенту объявлен инструмент %s", name)
		}
	}
	sub := func(match func(chat.AgentState) bool) func(chat.Event) bool {
		return func(ev chat.Event) bool {
			return ev.Kind == chat.EventAgent && !agtIsMain(ev.Agent) && match(*ev.Agent)
		}
	}
	e.wait(id, 1, "начало субагента", sub(func(a chat.AgentState) bool {
		return a.State == chat.AgentRunning && a.Title == "t1" && a.Context == chat.ContextUse{Window: 1000, Threshold: 700}
	}))
	e.wait(id, 1, "ответ модели субагента", sub(func(a chat.AgentState) bool {
		return a.Action == "" && a.Context == chat.ContextUse{Used: 100, Window: 1000, Threshold: 700} && a.InputTokens == 90 && a.OutputTokens == 10
	}))
	e.wait(id, 1, "чтение a.go", sub(func(a chat.AgentState) bool { return a.Action == "read_file a.go" && a.Context.Used == 100 }))
}

// Сценарий «Сбой субагента»: причина вместо ответа, второй ответ на месте.
func TestChatExploreFailures(t *testing.T) {
	t.Parallel()
	type outcome struct {
		res executor.ExecResult
		err error
	}
	for name, tc := range map[string]struct {
		got   outcome
		want  string
		state string
	}{
		"ошибка":           {outcome{err: errors.New("нет связи")}, "failed: нет связи", "failed"},
		"срок":             {outcome{res: executor.ExecResult{TimedOut: true, IsError: true, ResultText: "половина"}}, "failed: timed out after 10m0s", "failed"},
		"ошибка агента":    {outcome{res: executor.ExecResult{IsError: true, ResultText: "предел шагов"}}, "failed: предел шагов", "failed"},
		"без объяснения":   {outcome{res: executor.ExecResult{IsError: true}}, "failed: the subagent failed", "failed"},
		"пустой ответ":     {outcome{res: executor.ExecResult{ResultText: " \n"}}, "failed: the subagent returned no answer", "failed"},
		"и второй упал":    {outcome{err: errors.New("нет связи")}, "failed: нет связи", "failed"},
		"никто не упал":    {outcome{res: executor.ExecResult{ResultText: "А"}}, "А", "done"},
		"сырой транскрипт": {outcome{res: executor.ExecResult{ResultText: "А", RawOutput: []byte(`["raw"]`)}}, "А", "done"},
	} {
		t.Run(name, func(t *testing.T) {
			all := name == "и второй упал"
			x := &agtExplorer{run: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if req.Prompt == "первое" || all {
					return tc.got.res, tc.got.err
				}
				return executor.ExecResult{ResultText: "Б"}, nil
			}}
			st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "первое", "второе")), chtText("дальше")))
			e := chtNew(t, st, agtUse(x))
			id := e.create()
			e.send(id, "ищи")
			if turn := e.ended(id, 1); turn.State != history.TurnDone {
				t.Fatalf("ход не продолжился: %+v", turn)
			}
			second := "Б"
			if all {
				second = tc.want
			}
			text, isErr := agtResult(t, st.all()[1])
			if want := "## t1\n" + tc.want + "\n\n## t2\n" + second; text != want || isErr != all {
				t.Errorf("результат: %q, ошибка %v; нужно %q", text, isErr, want)
			}
			a := e.open(id).Agents[1]
			if a.State != tc.state || a.Result != strings.TrimPrefix(tc.want, "failed: ") {
				t.Errorf("запись: %+v", a)
			}
			if raw, err := e.svc.AgentTranscript(context.Background(), id, a.ID); err != nil || string(raw) != string(tc.got.res.RawOutput) {
				t.Errorf("транскрипт: %q, %v", raw, err)
			}
		})
	}
}

// Сценарий «Остановка»: и работающий, и ждущий места.
func TestChatExploreStopped(t *testing.T) {
	t.Parallel()
	x := &agtExplorer{started: make(chan string, 2), run: func(ctx context.Context, _ executor.ExecRequest) (executor.ExecResult, error) {
		<-ctx.Done()
		return executor.ExecResult{ResultText: "не успел", IsError: true}, nil
	}}
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А", "Б")), chtText("готов")))
	e := chtNew(t, st, agtUse(x))
	cfg, _ := e.config("")
	p := cfg.Profiles["local"]
	p.OptimalJobs = 1
	cfg.Profiles["local"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	id := e.create()
	e.send(id, "ищи")
	agtReceive(t, x.started)
	e.must(e.svc.Stop(context.Background(), id))
	if turn := e.ended(id, 1); turn.State != history.TurnStopped {
		t.Errorf("ход: %+v", turn)
	}
	if len(x.asked) != 1 {
		t.Errorf("запущено субагентов: %d", len(x.asked))
	}
	for _, a := range e.open(id).Agents {
		if a.State != "stopped" || a.EndedAt.IsZero() || a.Action != "" {
			t.Errorf("агент: %+v", a)
		}
	}
	// Место освободилось, диалог продолжается.
	e.send(id, "дальше")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Errorf("следующий ход: %+v", turn)
	}
}

// Приложение закрыли во время поиска: после запуска субагент прерван, а не остановлен человеком.
func TestChatExploreInterruptedByClose(t *testing.T) {
	t.Parallel()
	x := &agtExplorer{started: make(chan string, 1), run: func(ctx context.Context, _ executor.ExecRequest) (executor.ExecResult, error) {
		<-ctx.Done()
		return executor.ExecResult{}, ctx.Err()
	}}
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А")))), agtUse(x))
	id := e.create()
	e.send(id, "ищи")
	agtReceive(t, x.started)
	e.restart()
	st := e.open(id)
	if st.Turns[0].State != history.TurnInterrupted || st.Agents[0].State != "interrupted" ||
		st.Agents[1].State != "interrupted" || st.Agents[1].EndedAt.IsZero() || st.Agents[1].Result != "" {
		t.Errorf("после запуска: ход %+v, агенты %+v", st.Turns[0], st.Agents)
	}
}

// Мест столько, сколько optimal_jobs, и они общие для всех диалогов.
func TestChatExploreSlotsAreShared(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*config.Profile){
		"профиль": func(p *config.Profile) { p.OptimalJobs = 2 },
		"модель":  func(p *config.Profile) { p.Models = map[string]config.StandModel{p.Model: {OptimalJobs: 2}} },
	} {
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			x := &agtExplorer{started: make(chan string, 6), run: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
				<-release
				return executor.ExecResult{ResultText: "ок"}, nil
			}}
			st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
				if len(r.Messages) == 1 {
					return chtCalls(agtExplore("e1", "А", "Б", "В"))
				}
				return chtText("готово")
			})
			e := chtNew(t, st, agtUse(x))
			cfg, _ := e.config("")
			p := cfg.Profiles["local"]
			set(&p)
			cfg.Profiles["local"] = p
			e.shutdown()
			e.load = func(string) (*config.Config, error) { return cfg, nil }
			e.start()
			a, b := e.create(), e.create()
			e.send(a, "раз")
			e.send(b, "два")
			agtReceive(t, x.started)
			agtReceive(t, x.started)
			select {
			case <-x.started:
				t.Error("третий субагент начал при двух местах")
			case <-time.After(200 * time.Millisecond):
			}
			close(release)
			e.ended(a, 1)
			e.ended(b, 1)
			if x.most != 2 || len(x.asked) != 6 {
				t.Errorf("одновременно %d из %d", x.most, len(x.asked))
			}
		})
	}
}

// Сценарий «Локальная модель недоступна»: причина модели, ход продолжается.
func TestChatExploreStandDown(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А")), chtText("обойдусь")))
	e := chtNew(t, st, agtUse(native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}})))
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	cfg, _ := e.config("")
	p := cfg.Profiles["local"]
	p.BaseURL = down.URL
	cfg.Profiles["local"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "other"))
	e.send(id, "ищи")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	text, isErr := agtResult(t, st.all()[1])
	if !isErr || !strings.HasPrefix(text, "## t1\nfailed: ") || len(text) < len("## t1\nfailed: ")+10 {
		t.Errorf("результат: %q, %v", text, isErr)
	}
	if len(st.all()) != 2 {
		t.Errorf("запросов к модели оркестратора: %d", len(st.all()))
	}
}

func TestChatExploreNeedsLocalStand(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А")), chtText("ок")))
	x := &agtExplorer{}
	e := chtNew(t, st, agtUse(x))
	cfg, _ := e.config("")
	cfg.DefaultLocal = "paid"
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.shutdown()
	e.start()
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "local"))
	e.send(id, "ищи")
	e.ended(id, 1)
	for _, tool := range st.all()[0].Tools {
		if tool.Name == "explore" {
			t.Error("explore объявлен без локального стенда")
		}
	}
	if text, isErr := agtResult(t, st.all()[1]); !isErr || !strings.Contains(text, "unknown tool") || len(x.asked) != 0 {
		t.Errorf("вызов: %q, %v", text, isErr)
	}
}

func TestChatExploreBadInput(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ input, want string }{
		"не объект":     {`[]`, "invalid explore input"},
		"нет поручений": {`{"tasks":[]}`, "got 0"},
		"четыре":        {`{"tasks":[{"title":"a","prompt":"b"},{"title":"a","prompt":"b"},{"title":"a","prompt":"b"},{"title":"a","prompt":"b"}]}`, "got 4"},
		"без названия":  {`{"tasks":[{"title":"a","prompt":"b"},{"title":" ","prompt":"b"}]}`, "task 2 needs"},
		"без поручения": {`{"tasks":[{"title":"a"}]}`, "task 1 needs"},
	} {
		t.Run(name, func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("e1", "explore", tc.input)), chtText("ок")))
			x := &agtExplorer{}
			e := chtNew(t, st, agtUse(x))
			id := e.create()
			e.must(e.svc.SetMode(context.Background(), id, chat.ModePlan)) // инструмент есть в обоих режимах
			e.send(id, "ищи")
			e.ended(id, 1)
			if text, isErr := agtResult(t, st.all()[1]); !isErr || !strings.Contains(text, tc.want) {
				t.Errorf("результат: %q, %v", text, isErr)
			}
			if len(x.asked) != 0 || len(e.open(id).Agents) != 1 {
				t.Error("субагент запущен")
			}
		})
	}
}

// Состояние оркестратора: действие, ожидание человека, расход, заполнение, модель.
func TestChatOrchestratorState(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "read_file", `{"path":"a.txt"}`), chtTerminal("t2", "echo 1 && echo 2")), chtText("готово"),
		chtCalls(chtCall("q1", "ask_user", `{"questions":[{"question":"Как?","kind":"text"}]}`)), chtText("понял"), chtText("другая")))
	e := chtNew(t, st, nil)
	e.window = 1000
	cfg, _ := e.config("")
	p := cfg.Profiles["other"]
	p.Lane = config.LanePaid
	cfg.Profiles["other"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	e.write("a.txt", "x")
	id := e.create()
	if a := e.open(id).Agents; len(a) != 1 || a[0] != (chat.AgentState{Role: chat.RoleOrchestrator, State: chat.AgentIdle, Model: "local", Context: chat.ContextUse{Window: 1000, Threshold: 700}}) {
		t.Errorf("новый диалог: %+v", a)
	}
	e.send(id, "сделай")
	first := e.agtMain(id, 1, "начало", func(chat.AgentState) bool { return true })
	if first.State != chat.AgentRunning || first.Action != "" || first.Title != "сделай" || first.Turn != 1 || first.Model != "local" || first.Paid || first.StartedAt.IsZero() {
		t.Errorf("начало: %+v", first)
	}
	e.agtMain(id, 1, "чтение", func(a chat.AgentState) bool {
		return a.State == chat.AgentRunning && a.Action == "read_file a.txt" && a.Context.Used == 24 && a.InputTokens == 17 && a.OutputTokens == 7
	})
	card := e.card(id, 1)
	waits := e.agtMain(id, 1, "ждёт решения", func(a chat.AgentState) bool { return a.State == chat.AgentWaiting })
	if waits.Action != "terminal echo 1 && echo 2" {
		t.Errorf("ждёт: %+v", waits)
	}
	if a := e.open(id).Agents[0]; a.State != chat.AgentWaiting || a.InputTokens != 17 {
		t.Errorf("снимок во время ожидания: %+v", a)
	}
	e.must(e.svc.Decide(ctx, id, card.ID, chat.Decision{Allow: true}))
	e.agtMain(id, 2, "снова работает", func(a chat.AgentState) bool {
		return a.Action == "terminal echo 1 && echo 2" && a.State == chat.AgentRunning
	})
	e.ended(id, 1)
	done := e.agtMain(id, 1, "конец", func(a chat.AgentState) bool { return a.State == "done" })
	if done.Action != "" || done.EndedAt.IsZero() || done.InputTokens != 34 || done.OutputTokens != 14 {
		t.Errorf("конец: %+v", done)
	}

	// Второй ход: расход и заполнение известны с первого события.
	e.send(id, "ещё")
	again := e.agtMain(id, 1, "второй ход", func(a chat.AgentState) bool { return a.Turn == 2 })
	if again.InputTokens != 34 || again.OutputTokens != 14 || again.Context != (chat.ContextUse{Used: 24, Window: 1000, Threshold: 700}) || !again.EndedAt.IsZero() {
		t.Errorf("начало второго хода: %+v", again)
	}
	q := e.card(id, 2)
	e.agtMain(id, 1, "ждёт ответа", func(a chat.AgentState) bool { return a.Turn == 2 && a.State == chat.AgentWaiting })
	// Модель выбрана на будущее: ждущий ход ведёт прежняя.
	e.must(e.svc.SetModel(ctx, id, "other"))
	if a := e.open(id).Agents[0]; a.Model != "local" || a.Paid || a.InputTokens != 51 || a.Context.Used != 24 {
		t.Errorf("модель сменили во время хода: %+v", a)
	}
	e.mu.Lock()
	if slices.ContainsFunc(e.events, func(ev chat.Event) bool { return ev.Kind == chat.EventAgent && ev.Agent.Model == "other" }) {
		t.Error("событие о другой модели во время хода")
	}
	early := slices.ContainsFunc(e.events, func(ev chat.Event) bool {
		return ev.Kind == chat.EventContext && ev.Context.Used == 0 && !ev.Context.Compacting
	})
	e.mu.Unlock()
	if !early {
		t.Error("нет события о заполнении выбранной модели")
	}
	e.must(e.svc.SetModel(ctx, id, "local"))
	e.restart()
	if a := e.open(id).Agents[0]; a.State != chat.AgentWaiting || a.Title != "ещё" || a.Model != "local" || a.Turn != 2 {
		t.Errorf("вопрос после перезапуска: %+v", a)
	}
	e.must(e.svc.Answer(ctx, id, q.ID, []chat.Answer{{Text: "так"}}))
	e.ended(id, 2)
	e.agtMain(id, 1, "ответ получен", func(a chat.AgentState) bool { return a.Turn == 2 && a.State == chat.AgentRunning })

	e.must(e.svc.SetModel(ctx, id, "other"))
	sw := e.agtMain(id, 1, "смена модели", func(a chat.AgentState) bool { return a.Model == "other" })
	if !sw.Paid || sw.InputTokens != 0 || sw.Context.Used != 0 || sw.State != "done" {
		t.Errorf("другая модель: %+v", sw)
	}
	e.send(id, "третий")
	e.ended(id, 3)
	if a := e.agtMain(id, 1, "платный ход", func(a chat.AgentState) bool { return a.Turn == 3 && a.State == chat.AgentRunning }); !a.Paid || a.Model != "other" {
		t.Errorf("платный ход: %+v", a)
	}
	if a := e.open(id).Agents[0]; a.Model != "other" || !a.Paid || a.InputTokens != 17 || a.OutputTokens != 7 {
		t.Errorf("после хода другой модели: %+v", a)
	}
}

// Сжатие видно в состоянии оркестратора, а после него заполнение неизвестно.
func TestChatOrchestratorCompaction(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText("сводка")
		}
		return chtText(chtLong("слово"))
	})
	e := chtNew(t, st, nil)
	e.window = 100000
	id := e.create()
	for i := 1; i <= 5; i++ {
		e.send(id, "ещё")
		e.ended(id, i)
	}
	e.must(e.svc.Compact(context.Background(), id))
	e.agtMain(id, 1, "сжимает", func(a chat.AgentState) bool { return a.Context.Compacting && a.Turn == 5 })
	e.send(id, "дальше")
	e.ended(id, 6)
	e.mu.Lock()
	defer e.mu.Unlock()
	var after []chat.AgentState
	seen := false
	for _, ev := range e.events {
		if ev.Kind == chat.EventAgent {
			seen = seen || ev.Agent.Context.Compacting
			if seen && !ev.Agent.Context.Compacting {
				after = append(after, *ev.Agent)
			}
		}
	}
	if len(after) == 0 || after[0].Context.Used != 0 || after[0].Context.Window != 100000 || after[0].Turn != 5 {
		t.Errorf("после сжатия: %+v", after)
	}
}

// Профиль без model: и диалог, и субагенты работают с активной моделью стенда.
func TestChatModelFromStand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	x := &agtExplorer{run: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ResultText: "нашёл"}, nil
	}}
	st := chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А")), chtText("ок"), chtText("ещё ок")))
	st.models = `{"data":[{"id":"live-model","meta":{"n_ctx":5000}}]}`
	e := chtNew(t, st, agtUse(x))
	cfg, _ := e.config("")
	p := cfg.Profiles["local"]
	p.Model = ""
	cfg.Profiles["local"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	id := e.create()
	e.send(id, "ищи")
	if turn := e.ended(id, 1); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	if got := st.all()[0].Model; got != "live-model" {
		t.Errorf("модель запроса %q", got)
	}
	if len(x.asked) != 1 || x.asked[0].Profile.Model != "live-model" {
		t.Errorf("модель субагента: %+v", x.asked)
	}
	if u := e.open(id).Context; u.Window != 5000 || u.Used == 0 {
		t.Errorf("заполнение: %+v", u)
	}
	// Стенд пропал: сообщение не отправлено, в диалоге ничего не изменилось.
	st.mu.Lock()
	st.models = ""
	st.mu.Unlock()
	if err := e.svc.Send(ctx, id, "дальше"); !errors.Is(err, run.ErrStandUnavailable) {
		t.Errorf("стенд не отвечает: %v", err)
	}
	if s := e.open(id); len(s.Turns) != 1 || len(s.Queue) != 0 {
		t.Errorf("диалог изменился: %+v", s.Turns)
	}
	// Оркестратору на другой модели стенд нужен только при поручении.
	e.must(e.svc.SetModel(ctx, id, "other"))
	e.stand.mu.Lock()
	e.stand.script = func(_ int, r chtRequest) chtReply {
		if strings.Contains(r.last(), "ещё раз") {
			return chtCalls(agtExplore("e2", "Б"))
		}
		return chtText("обойдусь")
	}
	e.stand.mu.Unlock()
	e.send(id, "ещё раз")
	if turn := e.ended(id, 2); turn.State != history.TurnDone {
		t.Fatalf("ход: %+v", turn)
	}
	reqs := st.all()
	if text, isErr := agtResult(t, reqs[len(reqs)-1]); !isErr || !strings.HasPrefix(text, "explore failed: query local model server") || len(x.asked) != 1 {
		t.Errorf("поручение: %q, %v", text, isErr)
	}
}

// Остановка прерывает и опрос стенда, который молчит.
func TestChatExploreStoppedWhileStandIsSilent(t *testing.T) {
	t.Parallel()
	asked := make(chan string, 1)
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Path
		<-r.Context().Done()
	}))
	t.Cleanup(func() { silent.CloseClientConnections(); silent.Close() })
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(agtExplore("e1", "А")))), agtUse(&agtExplorer{}))
	cfg, _ := e.config("")
	p := cfg.Profiles["local"]
	p.BaseURL, p.Model = silent.URL, ""
	cfg.Profiles["local"] = p
	e.shutdown()
	e.load = func(string) (*config.Config, error) { return cfg, nil }
	e.start()
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "other"))
	e.send(id, "ищи")
	agtReceive(t, asked)
	begin := time.Now()
	e.must(e.svc.Stop(context.Background(), id))
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("остановка ждала стенд: %s", took)
	}
	if turn := e.ended(id, 1); turn.State != history.TurnStopped {
		t.Errorf("ход: %+v", turn)
	}
}
