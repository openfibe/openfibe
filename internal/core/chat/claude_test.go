package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
)

var clOff = false

// clEnv — диалог, который ведёт поддельный claude.
type clEnv struct {
	*chtEnv
	dir string
	id  string
}

func clNew(t *testing.T, script fakeScript, options func(*chat.Options)) *clEnv {
	t.Helper()
	dir := t.TempDir()
	data, _ := json.Marshal(script)
	if err := os.WriteFile(filepath.Join(dir, "script.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	exe := codextest.Launcher(t, fakeEnv, dir)
	st := chtNewStand(t, chtOK)
	e := chtNew(t, st, func(o *chat.Options) {
		o.Claude = exe
		if options != nil {
			options(o)
		}
	})
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local":  {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test"},
			"opus":   {Kind: config.KindClaudeSub, Model: "opus", Lane: config.LanePaid},
			"sonnet": {Kind: config.KindClaudeSub, Model: "sonnet", Lane: config.LanePaid},
			// Claude с выключенным поиском (chat-web).
			"nosearch": {Kind: config.KindClaudeSub, Model: "haiku", Lane: config.LanePaid, WebSearch: &clOff},
			// Стенд не отвечает: модель недоступна.
			"down": {Kind: config.KindLocalStand, BaseURL: "http://127.0.0.1:1"},
		}}, nil
	}
	e.restart()
	c := &clEnv{chtEnv: e, dir: dir}
	c.id = e.create()
	e.must(e.svc.SetModel(context.Background(), c.id, "opus"))
	return c
}

// runs — запуски claude по журналу подделки.
func (c *clEnv) runs() []fakeLog {
	var out []fakeLog
	for _, l := range fakeReadLog(filepath.Join(c.dir, "log.jsonl")) {
		if l.Args != nil {
			out = append(out, l)
		}
	}
	return out
}

// result — результат вызова id, который получил claude.
func (c *clEnv) result(id string) (fakeLog, bool) {
	for _, l := range fakeReadLog(filepath.Join(c.dir, "log.jsonl")) {
		if l.Call == id {
			return l, true
		}
	}
	return fakeLog{}, false
}

func argOf(args []string, name string) (string, bool) {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return "", false
	}
	return args[i+1], true
}

func step(text string, calls ...fakeCall) fakeStep { return fakeStep{Text: text, Calls: calls} }

func call(id, name, input string) fakeCall {
	return fakeCall{ID: id, Name: name, Input: json.RawMessage(input)}
}

const clQuestion = `{"questions":[{"question":"Colour?","kind":"text"}]}`

// Сценарий «Ход с Claude»: поток, инструменты через MCP, учёт токенов и окна;
// следующее сообщение продолжает ту же сессию.
func TestClaudeTurn(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("Reading.", call("t1", "read_file", `{"path":"a.txt"}`)), step("Done.")},
		{step("More.")},
	}}, nil)
	c.write("a.txt", "alpha")
	c.send(c.id, "hi")
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 1 {
		t.Fatalf("запусков %d", len(runs))
	}
	args := runs[0].Args
	for _, want := range [][2]string{{"--model", "opus"}, {"--tools", "WebSearch"}, {"--setting-sources", ""}, {"--output-format", "stream-json"}, {"--allowedTools", "mcp__fibe__* WebSearch"}} {
		if got, ok := argOf(args, want[0]); !ok || got != want[1] {
			t.Errorf("%s = %q, %v; нужно %q", want[0], got, ok, want[1])
		}
	}
	session, _ := argOf(args, "--session-id")
	if session == "" || !slices.Contains(args, "--strict-mcp-config") || slices.Contains(args, "--resume") {
		t.Errorf("аргументы: %q", args)
	}
	if runs[0].Stdin != "hi" {
		t.Errorf("первое сообщение: %q", runs[0].Stdin)
	}
	if !slices.Contains(runs[0].Tools, "read_file") || !slices.Contains(runs[0].Tools, "ask_user") || slices.Contains(runs[0].Tools, "attempt_completion") {
		t.Errorf("инструменты: %q", runs[0].Tools)
	}
	if runs[0].Timeout != "604800000/604800000" {
		t.Errorf("срок вызова: %s", runs[0].Timeout)
	}
	if r, ok := c.result("t1"); !ok || !strings.Contains(r.Result, "alpha") || r.IsError {
		t.Errorf("результат read_file: %+v", r)
	}
	tr := c.transcript(c.id)
	chtContains(t, "история", tr, `"name":"read_file"`, `"tool_use_id":"t1"`, "alpha", "Done.")
	rvdAbsent(t, "история", tr, "mcp__fibe__", "caller")
	var replies []history.Message
	for _, m := range c.open(c.id).Messages {
		if m.Role == "assistant" {
			replies = append(replies, m)
		}
	}
	if len(replies) != 2 || replies[0].InputTokens != 23 || replies[0].CachedTokens != 100 || replies[0].OutputTokens != 9 || replies[0].Model != "opus" {
		t.Errorf("ответы: %+v", replies)
	}
	c.wait(c.id, 1, "часть ответа", func(ev chat.Event) bool {
		return ev.Kind == chat.EventDelta && ev.Delta.Text == "Read"
	})
	if u := c.open(c.id).Context; u.Window != 200000 || u.Used == 0 {
		t.Errorf("контекст: %+v", u)
	}

	c.send(c.id, "more")
	if got := c.ended(c.id, 2); got.State != history.TurnDone {
		t.Fatalf("ход 2: %+v", got)
	}
	runs = c.runs()
	if got, _ := argOf(runs[1].Args, "--resume"); got != session || runs[1].Stdin != "more" || slices.Contains(runs[1].Args, "--session-id") {
		t.Errorf("второй запуск: %q, %q", runs[1].Args, runs[1].Stdin)
	}
}

// Откат того, что знает сессия, — новая сессия с пересказом оставшегося.
func TestClaudeRevertStartsNewSession(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("w1", "write_file", `{"path":"a.txt","content":"beta"}`)), step("One.")},
		{step("Two.")},
		{step("Three.")},
		{step("Four.")},
	}}, nil)
	c.write("a.txt", "alpha")
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	rvtTurn(c.chtEnv, c.id, 2, "second", 0)
	if c.read("a.txt") != "beta" {
		t.Fatalf("a.txt %q", c.read("a.txt"))
	}
	ctx := context.Background()
	pre, err := c.svc.PreviewRevert(ctx, c.id, rvtUser(c.chtEnv, c.id, 1))
	c.must(err)
	_, err = c.svc.Revert(ctx, c.id, rvtUser(c.chtEnv, c.id, 1), history.RevertAll, pre.Files, nil)
	c.must(err)
	rvtTurn(c.chtEnv, c.id, 3, "third", 0)
	runs := c.runs()
	first, _ := argOf(runs[0].Args, "--session-id")
	third, ok := argOf(runs[2].Args, "--session-id")
	if !ok || third == first || slices.Contains(runs[2].Args, "--resume") {
		t.Fatalf("третий запуск: %q", runs[2].Args)
	}
	chtContains(t, "пересказ", runs[2].Stdin, "This conversation started before this session", "first", "One.", "beta", "third")
	rvdAbsent(t, "пересказ", runs[2].Stdin, "second", "Two.")
	// Откат был до начала новой сессии: она его не знала и продолжается.
	rvtTurn(c.chtEnv, c.id, 4, "fourth", 0)
	runs = c.runs()
	if got, _ := argOf(runs[3].Args, "--resume"); got != third || runs[3].Stdin != "fourth" {
		t.Fatalf("четвёртый запуск: %q, %q", runs[3].Args, runs[3].Stdin)
	}
}

// Другая модель — новая сессия с пересказом.
func TestClaudeModelChangeStartsNewSession(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("One.")}, {step("Two.")}}}, nil)
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	c.must(c.svc.SetModel(context.Background(), c.id, "sonnet"))
	rvtTurn(c.chtEnv, c.id, 2, "second", 0)
	runs := c.runs()
	if m, _ := argOf(runs[1].Args, "--model"); m != "sonnet" || slices.Contains(runs[1].Args, "--resume") {
		t.Errorf("второй запуск: %q", runs[1].Args)
	}
	chtContains(t, "пересказ", runs[1].Stdin, "first", "One.", "second")
}

// Сценарий «Вопрос ждёт ответа внутри вызова»: процесс тот же, ответ — результат вызова.
func TestClaudeQuestionAnsweredInCall(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("q1", "ask_user", clQuestion)), step("Blue it is.")},
	}}, nil)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	time.Sleep(100 * time.Millisecond)
	if st := c.open(c.id); len(st.Pending) != 1 || st.Turns[0].State != history.TurnRunning {
		t.Fatalf("ожидание: %+v", st)
	}
	c.must(c.svc.Answer(context.Background(), c.id, p.ID, []chat.Answer{{Text: "blue"}}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if n := len(c.runs()); n != 1 {
		t.Errorf("запусков %d", n)
	}
	if r, ok := c.result("q1"); !ok || !strings.Contains(r.Result, "blue") {
		t.Errorf("ответ claude: %+v", r)
	}
	chtContains(t, "история", c.transcript(c.id), "blue", "Blue it is.")
}

func TestClaudeAutoStartSwarm(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("s1", "start_swarm", swmCall)), step("Done.")},
	}}, func(o *chat.Options) { o.Swarm = &swmEngine{} })
	swmGit(c.chtEnv)
	run := swmAutoRun(c.chtEnv, c.id, 1)
	if r, ok := c.result("s1"); !ok || r.IsError || !strings.Contains(r.Result, "queued") {
		t.Fatalf("ответ для claude: %+v", r)
	}
	swmWaitRun(c.chtEnv, c.id, run.ID, history.RunRunning)
}

// Ответ на карточку, которую ждёт вызов claude, не требует исправной текущей
// модели: ход продолжает сам вызов.
func TestClaudeCardsWithModelDown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("q1", "ask_user", clQuestion)), step("", call("s1", "start_swarm", stlCall)), step("Done.")},
	}}, func(o *chat.Options) { o.Swarm, o.SaveToolchain = &swmEngine{}, (&stlStore{}).save })
	stlGit(c.chtEnv, stlMaven)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	c.must(c.svc.SetModel(ctx, c.id, "down"))
	c.must(c.svc.Answer(ctx, c.id, p.ID, []chat.Answer{{Text: "blue"}}))
	sw := c.card(c.id, 2)
	var card chat.SwarmCard
	c.must(json.Unmarshal(sw.Payload, &card))
	c.must(c.svc.RejectSwarm(ctx, c.id, card.Run, "later"))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if r, ok := c.result("s1"); !ok || !r.IsError || !strings.Contains(r.Result, "declined the swarm run: later") {
		t.Errorf("отказ от роя для claude: %+v", r)
	}
	if n := len(c.runs()); n != 1 {
		t.Errorf("запусков %d", n)
	}
}

func TestClaudeQuestionDeclined(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("q1", "ask_user", clQuestion)), step("never")},
		{step("ok")},
	}}, nil)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	c.must(c.svc.Reject(context.Background(), c.id, p.ID))
	if got := c.ended(c.id, 1); got.State != history.TurnStopped || got.Reason != "the user declined to answer" {
		t.Fatalf("ход: %+v", got)
	}
	tr := c.transcript(c.id)
	chtContains(t, "история", tr, "declined to answer")
	rvdAbsent(t, "история", tr, "never")
	rvtTurn(c.chtEnv, c.id, 2, "then you", 0)
	runs := c.runs()
	if slices.Contains(runs[1].Args, "--resume") {
		t.Errorf("после отказа сессия продолжена: %q", runs[1].Args)
	}
	chtContains(t, "пересказ", runs[1].Stdin, "declined to answer", "then you")
}

// Закрытие приложения с открытым вопросом: ответ продолжает ход новой сессией.
func TestClaudeQuestionAfterRestart(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("q1", "ask_user", clQuestion))},
		{step("Blue it is.")},
	}}, nil)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	c.restart()
	c.must(c.svc.Answer(context.Background(), c.id, p.ID, []chat.Answer{{Text: "blue"}}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 2 || slices.Contains(runs[1].Args, "--resume") {
		t.Fatalf("запуски: %+v", runs)
	}
	chtContains(t, "пересказ", runs[1].Stdin, "pick", "Colour?", "blue", "Continue the work from this point.")
}

// Карточка команды ждёт решения внутри вызова.
func TestClaudeCommandDecision(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("c1", "terminal", `{"command":"touch b.txt"}`)), step("ok")},
	}}, nil)
	c.send(c.id, "make b")
	p := c.card(c.id, 1)
	if p.Kind != history.PendingCommand {
		t.Fatalf("карточка: %+v", p)
	}
	c.must(c.svc.Decide(context.Background(), c.id, p.ID, chat.Decision{Allow: true}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if _, err := os.Stat(c.path("b.txt")); err != nil {
		t.Errorf("команда не исполнена: %v", err)
	}
	if n := len(c.runs()); n != 1 {
		t.Errorf("запусков %d", n)
	}
}

// claude умер, пока команда ждала решения: ход кончается сбоем, карточка закрыта.
func TestClaudeDiedOnCommandCard(t *testing.T) {
	t.Parallel()
	died := fakeStep{Abandon: true, Calls: []fakeCall{call("c1", "terminal", `{"command":"touch b.txt"}`)}}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{died}, {step("ok")}}}, nil)
	c.send(c.id, "make b")
	if p := c.card(c.id, 1); p.Kind != history.PendingCommand {
		t.Fatalf("карточка: %+v", p)
	}
	got := c.ended(c.id, 1)
	if got.State != history.TurnFailed || !strings.Contains(got.Reason, "fake claude died") {
		t.Fatalf("ход: %+v", got)
	}
	if st := c.open(c.id); len(st.Pending) != 0 {
		t.Fatalf("открытые карточки: %+v", st.Pending)
	}
	if got := rvtTurn(c.chtEnv, c.id, 2, "again", 0); got.State != history.TurnDone {
		t.Fatalf("ход 2: %+v", got)
	}
}

// Остановка снимает процесс и сохраняет начатый текст.
func TestClaudeStop(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{{Text: "Partial answer", Hang: true}}, {step("ok")}}}, nil)
	c.send(c.id, "go")
	c.wait(c.id, 1, "часть ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta })
	c.must(c.svc.Stop(context.Background(), c.id))
	if got := c.ended(c.id, 1); got.State != history.TurnStopped {
		t.Fatalf("ход: %+v", got)
	}
	chtContains(t, "история", c.transcript(c.id), "Partial answer")
	rvtTurn(c.chtEnv, c.id, 2, "again", 0)
	if slices.Contains(c.runs()[1].Args, "--resume") {
		t.Error("после остановки сессия продолжена")
	}
}

// Сессия пропала: тот же ход начинает новую.
func TestClaudeLostSession(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{NoResume: true, Runs: [][]fakeStep{{step("One.")}, nil, {step("Two.")}}}, nil)
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	if got := rvtTurn(c.chtEnv, c.id, 2, "second", 0); got.State != history.TurnDone {
		t.Fatalf("ход 2: %+v", got)
	}
	runs := c.runs()
	if len(runs) != 3 || !slices.Contains(runs[1].Args, "--resume") || slices.Contains(runs[2].Args, "--resume") {
		t.Fatalf("запуски: %+v", runs)
	}
	chtContains(t, "пересказ", runs[2].Stdin, "first", "One.", "second")
}

func TestClaudeFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		run  []fakeStep
		want []string
	}{
		"exit":  {[]fakeStep{{Exit: 3}}, []string{"claude stopped without a result", "fake claude exits"}},
		"error": {[]fakeStep{{Error: "boom"}}, []string{"claude: boom"}},
	} {
		t.Run(name, func(t *testing.T) {
			// Сбой после записанной правки: сессия могла её не узнать, следующий ход — новая.
			write := step("", call("w1", "write_file", `{"path":"a.txt","content":"beta"}`))
			c := clNew(t, fakeScript{Runs: [][]fakeStep{append([]fakeStep{write}, tc.run...), {step("ok")}}}, nil)
			c.write("a.txt", "alpha")
			got := rvtTurn(c.chtEnv, c.id, 1, "go", 0)
			if got.State != history.TurnFailed {
				t.Fatalf("ход: %+v", got)
			}
			chtContains(t, "причина", got.Reason, tc.want...)
			rvtTurn(c.chtEnv, c.id, 2, "again", 0)
			runs := c.runs()
			if slices.Contains(runs[1].Args, "--resume") {
				t.Fatalf("после сбоя сессия продолжена: %q", runs[1].Args)
			}
			chtContains(t, "пересказ", runs[1].Stdin, "go", "a.txt", "again")
		})
	}
}

// Приложение упало посреди хода: связь с сессией осталась, но ход не кончился
// успешно — следующий ход начинает новую сессию.
func TestClaudeInterruptedTurnStartsNewSession(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("One.")}, {step("Two.")}}}, nil)
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	ctx := context.Background()
	link, ok, err := c.store.ClaudeLink(ctx, c.id)
	if err != nil || !ok {
		t.Fatalf("связь: %v, %v", ok, err)
	}
	// Как после падения: ход 2 записал сообщение и остался «идущим», Recover его прервал.
	_, err = c.store.StartTurn(ctx, c.id, "opus", true)
	c.must(err)
	m, err := c.store.AppendMessage(ctx, history.Message{SessionID: c.id, Turn: 2, Role: "user", Content: json.RawMessage(`"crashed"`)})
	c.must(err)
	link.Synced = m.ID
	c.must(c.store.SetClaudeLink(ctx, link))
	c.restart()
	rvtTurn(c.chtEnv, c.id, 3, "third", 0)
	if runs := c.runs(); slices.Contains(runs[1].Args, "--resume") {
		t.Fatalf("после прерванного хода сессия продолжена: %q", runs[1].Args)
	}
}

// Ответ API записан по частям (вызов пришёл раньше конца ответа): вход и шаг
// у него посчитаны один раз.
func TestClaudeSplitReplyCountedOnce(t *testing.T) {
	t.Parallel()
	early := fakeStep{Early: true, Tail: "after", Calls: []fakeCall{call("r1", "read_file", `{"path":"a.txt"}`)}}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{early, step("done")}}}, nil)
	c.write("a.txt", "alpha")
	if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	chtContains(t, "история", c.transcript(c.id), "after", "done")
	want := []chat.ModelUsage{{Model: "opus", Paid: true, Turns: 1, InputTokens: 2 * 123, OutputTokens: 2 * 9}}
	if got := c.open(c.id).Usage.Models; !reflect.DeepEqual(got, want) {
		t.Fatalf("учёт:\n got %+v\nwant %+v", got, want)
	}
}

func TestClaudeStepLimit(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{
		step("", call("t1", "read_file", `{"path":"a.txt"}`)),
		step("", call("t2", "read_file", `{"path":"a.txt"}`)),
		step("never"),
	}}}, func(o *chat.Options) { o.MaxSteps = 2 })
	c.write("a.txt", "alpha")
	if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnLimit {
		t.Fatalf("ход: %+v", got)
	}
	rvdAbsent(t, "история", c.transcript(c.id), "never")
}

// Сценарий «claude не установлен».
func TestClaudeMissing(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{}, func(o *chat.Options) { o.Claude = filepath.Join(t.TempDir(), "claude") })
	err := c.svc.Send(context.Background(), c.id, "hi")
	if err == nil || !strings.Contains(err.Error(), chat.ClaudeMissing) {
		t.Errorf("отправка: %v", err)
	}
	models, err := c.svc.Models(context.Background(), c.root)
	c.must(err)
	for _, m := range models {
		if m.Claude && m.Unavailable != chat.ClaudeMissing {
			t.Errorf("модель %+v", m)
		}
	}
}

// Сценарий «Счёт платных ходов»: три хода локальной модели, два хода Claude и
// сжатие Claude по кнопке — три платных хода и токены каждой модели отдельно.
func TestClaudeUsage(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("One.")}, {step("Two.")}, {step("SUMMARY of the chat")}, {step("Three.")}}}, nil)
	ctx := context.Background()
	c.must(c.svc.SetModel(ctx, c.id, "local"))
	for i := 1; i <= 3; i++ {
		rvtTurn(c.chtEnv, c.id, i, fmt.Sprintf("local %d", i), 0)
	}
	c.must(c.svc.SetModel(ctx, c.id, "opus"))
	rvtTurn(c.chtEnv, c.id, 4, "claude 1", 0)
	rvtTurn(c.chtEnv, c.id, 5, "claude 2", 0)
	want := chat.Usage{PaidTurns: 2, Models: []chat.ModelUsage{
		{Model: "local", Turns: 3, InputTokens: 3 * 17, OutputTokens: 3 * 7},
		{Model: "opus", Paid: true, Turns: 2, InputTokens: 2 * 123, OutputTokens: 2 * 9},
	}, Paid: history.Spend{Calls: 2, InputTokens: 2 * 123, OutputTokens: 2 * 9},
		Free: history.Spend{Calls: 3, InputTokens: 3 * 17, OutputTokens: 3 * 7}}
	if got := c.open(c.id).Usage; !reflect.DeepEqual(got, want) {
		t.Fatalf("учёт:\n got %+v\nwant %+v", got, want)
	}
	c.wait(c.id, 1, "событие учёта", func(ev chat.Event) bool {
		return ev.Kind == chat.EventUsage && ev.Usage.PaidTurns == 2
	})

	c.must(c.svc.Compact(ctx, c.id))
	runs := c.runs()
	if f, _ := argOf(runs[2].Args, "--output-format"); f != "json" || slices.Contains(runs[2].Args, "--mcp-config") {
		t.Fatalf("сводка: %q", runs[2].Args)
	}
	want.PaidTurns = 3
	want.Models[1].Turns = 3
	want.Models[1].InputTokens += 50
	want.Models[1].OutputTokens += 6
	want.Paid = history.Spend{Calls: 3, InputTokens: want.Models[1].InputTokens, OutputTokens: want.Models[1].OutputTokens}
	if got := c.open(c.id).Usage; !reflect.DeepEqual(got, want) {
		t.Fatalf("учёт после сжатия:\n got %+v\nwant %+v", got, want)
	}
	// Следующий ход — новая сессия с пересказом от сводки.
	rvtTurn(c.chtEnv, c.id, 6, "claude 3", 0)
	runs = c.runs()
	if slices.Contains(runs[3].Args, "--resume") {
		t.Errorf("после сжатия сессия продолжена: %q", runs[3].Args)
	}
	chtContains(t, "пересказ", runs[3].Stdin, "SUMMARY of the chat", "claude 3")
}
