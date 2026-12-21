package chat_test

import (
	"context"
	"encoding/base64"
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
	"github.com/openfibe/openfibe/internal/core/skills"
)

// cxEnv — диалог, который ведёт поддельный codex; профиль opus — поддельный claude.
type cxEnv struct {
	*clEnv
	log string // каталог журнала подделки
}

func cxNew(t *testing.T, app codextest.App, claude fakeScript, options func(*chat.Options)) *cxEnv {
	t.Helper()
	bin, log := codextest.InstallLocal(t, codextest.Script{App: app})
	c := &cxEnv{clEnv: clNew(t, claude, options), log: log}
	load := c.load
	c.load = func(repo string) (*config.Config, error) {
		cfg, err := load(repo)
		if err == nil {
			cfg.Profiles["gpt"] = config.Profile{Kind: config.KindCodexSub, Family: "gpt", Model: "gpt-6", Lane: config.LanePaid, Program: bin}
			cfg.Profiles["nogpt"] = config.Profile{Kind: config.KindCodexSub, Family: "gpt", Lane: config.LanePaid, Program: filepath.Join(c.dir, "no-codex")}
		}
		return cfg, err
	}
	c.restart()
	c.must(c.svc.SetModel(context.Background(), c.id, "gpt"))
	return c
}

// sent — запросы method, присланные codex.
func (c *cxEnv) sent(method string) []codextest.Request {
	return slices.DeleteFunc(codextest.Requests(c.log), func(r codextest.Request) bool { return r.Method != method })
}

// input — текст и картинки n-го хода.
func (c *cxEnv) input(n int) (text string, images []string) {
	c.t.Helper()
	turns := c.sent("turn/start")
	if n >= len(turns) {
		c.t.Fatalf("ходов codex %d, нужен %d", len(turns), n)
	}
	var p struct {
		Input []struct{ Type, Text, Path string }
	}
	c.must(json.Unmarshal(turns[n].Params, &p))
	for _, x := range p.Input {
		if x.Type == "localImage" {
			images = append(images, x.Path)
		}
		text += x.Text
	}
	return text, images
}

func cxCall(id, name, args string) codextest.AppCall {
	return codextest.AppCall{ID: id, Name: name, Args: args}
}

func cxTurn(replies ...codextest.Reply) codextest.Turn { return codextest.Turn{Replies: replies} }

func cxText(text string) codextest.Turn { return cxTurn(codextest.Reply{Text: text}) }

// roles — роли сообщений хода с видами блоков.
func (c *cxEnv) roles(turn int) []string {
	var out []string
	for _, m := range c.open(c.id).Messages {
		if m.Turn != turn {
			continue
		}
		var blocks []struct{ Type string }
		_ = json.Unmarshal(m.Content, &blocks)
		s := m.Role
		for _, b := range blocks {
			s += " " + b.Type
		}
		out = append(out, s)
	}
	return out
}

// Сценарии «Вызов инструмента», «Второй ход», «Окно от codex»; вызов приходит и
// после учёта токенов (режим кода), и до него.
func TestCodexTurn(t *testing.T) {
	t.Parallel()
	for name, direct := range map[string]bool{"code mode": false, "direct": true} {
		t.Run(name, func(t *testing.T) {
			id := "exec-1"
			if direct {
				id = "call_1"
			}
			c := cxNew(t, codextest.App{Turns: []codextest.Turn{
				cxTurn(codextest.Reply{Text: "Reading.", Calls: []codextest.AppCall{cxCall(id, "read_file", `{"path":"a.txt"}`)}, Direct: direct}, codextest.Reply{Text: "Done."}),
				cxText("More."),
			}}, fakeScript{}, nil)
			c.write("a.txt", "alpha")
			if got := rvtTurn(c.chtEnv, c.id, 1, "hi", 0); got.State != history.TurnDone {
				t.Fatalf("ход: %+v", got)
			}
			c.wait(c.id, 1, "часть ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta && ev.Delta.Text == "Read" })
			if a := codextest.Answers(c.log)[id]; a.IsError || !strings.Contains(a.Text, "alpha") {
				t.Errorf("ответ инструмента: %+v", a)
			}
			want := []string{"user text", "assistant text", "assistant tool_use", "user tool_result", "assistant text"}
			if direct {
				want = []string{"user text", "assistant text tool_use", "user tool_result", "assistant text"}
			}
			got := c.roles(1)
			got[0] = "user text" // текст человека хранится строкой
			if !slices.Equal(got, want) {
				t.Errorf("история: %q, нужно %q", got, want)
			}
			chtContains(t, "история", c.transcript(c.id), `"name":"read_file"`, `"tool_use_id":"`+id+`"`, "alpha", "Done.")
			st := c.open(c.id)
			if st.Context.Used != 85000 || st.Context.Window != 200000 {
				t.Errorf("контекст: %+v", st.Context)
			}
			wantUse := chat.Usage{PaidTurns: 1, PaidReads: 1, Paid: history.Spend{Calls: 1, InputTokens: 2 * 84000, OutputTokens: 2 * 1000}, Models: []chat.ModelUsage{{Model: "gpt", Paid: true, Turns: 1, InputTokens: 2 * 84000, OutputTokens: 2 * 1000}}}
			if !reflect.DeepEqual(st.Usage, wantUse) {
				t.Errorf("учёт:\n got %+v\nwant %+v", st.Usage, wantUse)
			}
			if got := rvtTurn(c.chtEnv, c.id, 2, "more", 0); got.State != history.TurnDone {
				t.Fatalf("ход 2: %+v", got)
			}
			if text, _ := c.input(1); text != "more" || len(c.sent("thread/start")) != 1 || len(c.sent("thread/resume")) != 1 {
				t.Errorf("второй ход: %q", text)
			}
			for _, method := range []string{"thread/start", "thread/resume"} {
				var params struct{ Sandbox, ApprovalPolicy, DeveloperInstructions string }
				c.must(json.Unmarshal(c.sent(method)[0].Params, &params))
				if params.Sandbox != "read-only" || params.ApprovalPolicy != "never" || !strings.Contains(params.DeveloperInstructions, "Native read-only alone") {
					t.Fatalf("%s: неверные параметры прав", method)
				}
			}
		})
	}
}

func TestCodexExploreSkill(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		project    bool
	}{
		{"empty catalog", "read-only project research", false},
		{"project skill", "project instructions", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := cxCall("exec-1", "invoke_skill", `{"name":"multi-agent"}`)
			c := cxNew(t, codextest.App{Turns: []codextest.Turn{
				cxTurn(codextest.Reply{Calls: []codextest.AppCall{call}}, codextest.Reply{Text: "Done."}),
			}}, fakeScript{}, func(o *chat.Options) {
				if tc.project {
					o.SkillRoots = func(repo string) []skills.Root {
						return []skills.Root{{Label: "claude", Dir: filepath.Join(repo, ".claude", "skills")}}
					}
				}
			})
			if tc.project {
				chtSkill(t, c.path(".claude/skills"), "multi-agent", "", tc.want)
			}
			if got := rvtTurn(c.chtEnv, c.id, 1, "search", 0); got.State != history.TurnDone {
				t.Fatalf("ход: %+v", got)
			}
			var params struct{ DeveloperInstructions string }
			c.must(json.Unmarshal(c.sent("thread/start")[0].Params, &params))
			if strings.Count(params.DeveloperInstructions, "\n- multi-agent:") != 1 {
				t.Fatalf("ожидался один multi-agent в каталоге: %s", params.DeveloperInstructions)
			}
			if a := codextest.Answers(c.log)[call.ID]; a.IsError || !strings.Contains(a.Text, tc.want) {
				t.Fatalf("ответ invoke_skill: %+v", a)
			}
		})
	}
}

func TestCodexExplicitProfile(t *testing.T) {
	t.Parallel()
	for _, sandbox := range []string{"readOnly", ""} {
		c := cxNew(t, codextest.App{SandboxType: sandbox, ApprovalPolicy: "on-request", Turns: []codextest.Turn{cxText("One"), cxText("Two")}}, fakeScript{}, nil)
		load := c.load
		c.load = func(repo string) (*config.Config, error) {
			cfg, err := load(repo)
			if err != nil {
				return nil, err
			}
			p := cfg.Profiles["gpt"]
			p.CodexSandbox, p.CodexApprovalPolicy = "read-only", "on-request"
			cfg.Profiles["gpt"] = p
			return cfg, nil
		}
		c.restart()
		for i, method := range []string{"thread/start", "thread/resume"} {
			got := rvtTurn(c.chtEnv, c.id, i+1, "hello", 0)
			if sandbox == "" {
				if got.State != history.TurnFailed || len(c.sent("turn/start")) != 0 {
					t.Fatalf("нет подтверждения песочницы: %+v", got)
				}
				break
			}
			if got.State != history.TurnDone || len(c.sent(method)) != 1 {
				t.Fatalf("%s: %+v", method, got)
			}
			var params struct{ Sandbox, ApprovalPolicy string }
			c.must(json.Unmarshal(c.sent(method)[0].Params, &params))
			if params.Sandbox != "read-only" || params.ApprovalPolicy != "on-request" {
				t.Fatalf("%s: %+v", method, params)
			}
		}
	}
}

func TestCodexProjectPermissions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, name := range []string{chat.PermAsk, "approve", chat.PermAllow, chat.PermDeny, chat.PermSandbox} {
		t.Run(name, func(t *testing.T) {
			mode := name
			approve := name == "approve"
			if approve {
				mode = chat.PermAsk
			}
			box := &prmBox{on: true}
			c := cxNew(t, codextest.App{Turns: []codextest.Turn{
				cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-1", "terminal", `{"command":"touch marker"}`)}}, codextest.Reply{Text: "Done"}),
			}}, fakeScript{}, box.options(t))
			c.must(c.svc.SetPermissions(ctx, c.id, mode))
			c.restart()
			if c.open(c.id).Session.Permissions != mode {
				t.Fatal("режим потерян")
			}
			c.send(c.id, "run")
			if mode == chat.PermAsk {
				card := c.card(c.id, 1)
				c.must(c.svc.Decide(ctx, c.id, card.ID, chat.Decision{Allow: approve}))
			}
			c.ended(c.id, 1)
			_, err := os.Stat(c.path("marker"))
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if (err == nil) != (approve || mode == chat.PermAllow) {
				t.Fatalf("неожиданное состояние marker: %v", err)
			}
			if (mode == chat.PermSandbox) != (len(box.runs()) > 0) {
				t.Fatalf("неожиданные вызовы песочницы: %v", box.runs())
			}
			a, ok := codextest.Answers(c.log)["exec-1"]
			if !ok || a.IsError != ((mode == chat.PermAsk && !approve) || mode == chat.PermDeny) {
				t.Fatalf("ответ: %+v", a)
			}
		})
	}
}

func TestCodexProjectGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	calls := []codextest.AppCall{
		cxCall("exec-1", "write_file", `{"path":"sub/file","content":"one"}`),
		cxCall("exec-2", "edit_file", `{"path":"sub/file","old_string":"one","new_string":"two"}`),
	}
	for i, cmd := range []string{"git init -q", "git status", "git add sub/file", "git -c user.name=Test -c user.email=test@example.org commit -m test", "git show HEAD:sub/file"} {
		calls = append(calls, cxCall(fmt.Sprintf("exec-%d", i+3), "terminal", fmt.Sprintf(`{"command":%q}`, cmd)))
	}
	var replies []codextest.Reply
	for _, call := range calls {
		replies = append(replies, codextest.Reply{Calls: []codextest.AppCall{call}})
	}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(append(replies, codextest.Reply{Text: "Done"})...)}}, fakeScript{}, nil)
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAllow))
	rvtTurn(c.chtEnv, c.id, 1, "commit", 0)
	answers := codextest.Answers(c.log)
	for _, call := range calls {
		if a, ok := answers[call.ID]; !ok || a.IsError {
			t.Fatalf("%s: %+v", call.ID, answers)
		}
	}
	if !strings.Contains(answers["exec-7"].Text, "two") {
		t.Fatalf("git: %+v", answers)
	}
}

// Поздний вызов исполнителя кода приходит между текстом и учётом следующего ответа.
func TestCodexTextDuringLateCall(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Text: "First."}, codextest.Reply{
			Text: "Checking.", Direct: true, Parallel: true,
			Calls: []codextest.AppCall{cxCall("exec-late", "ask_user", clQuestion)},
		}),
	}}, fakeScript{}, nil)
	c.send(c.id, "pick")
	card := c.card(c.id, 1)
	ev := c.wait(c.id, 1, "вызов", func(ev chat.Event) bool {
		return ev.Kind == chat.EventMessage && strings.Contains(string(ev.Message.Content), "exec-late")
	})
	st := c.open(c.id)
	if !reflect.DeepEqual(ev.Partial, st.Partial) {
		t.Errorf("поток в событии и снимке различается: %+v, %+v", ev.Partial, st.Partial)
	}
	if len(st.Partial) != 1 || st.Partial[0].Text != "Checking." {
		t.Errorf("потерян текст при вызове: %+v", st.Partial)
	}
	c.must(c.svc.Answer(context.Background(), c.id, card.ID, []chat.Answer{{Text: "blue"}}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if st := c.open(c.id); len(st.Partial) != 0 || strings.Count(c.transcript(c.id), "Checking.") != 1 {
		t.Fatal("после записи должен остаться один ответ")
	}
}

// Сценарий «Вопрос пользователю».
func TestCodexQuestion(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-q", "ask_user", clQuestion)}}, codextest.Reply{Text: "Blue it is."}),
	}}, fakeScript{}, nil)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	time.Sleep(100 * time.Millisecond)
	c.must(c.svc.Answer(context.Background(), c.id, p.ID, []chat.Answer{{Text: "blue"}}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if a := codextest.Answers(c.log)["exec-q"]; !strings.Contains(a.Text, "blue") {
		t.Errorf("ответ: %+v", a)
	}
	chtContains(t, "история", c.transcript(c.id), "blue", "Blue it is.")
	var cfg struct{ Config map[string]json.RawMessage }
	c.must(json.Unmarshal(c.sent("thread/start")[0].Params, &cfg))
	if got := string(cfg.Config["mcp_servers.fibe.tool_timeout_sec"]); got != "604800" {
		t.Errorf("срок вызова: %s", got)
	}
}

// results — сколько результатов записано у каждого вызова хода.
func (c *cxEnv) results(turn int) map[string]int {
	out := map[string]int{}
	for _, m := range c.open(c.id).Messages {
		var blocks []struct {
			Type      string
			ToolUseID string `json:"tool_use_id"`
		}
		_ = json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			if m.Turn == turn && b.Type == "tool_result" {
				out[b.ToolUseID]++
			}
		}
	}
	return out
}

// Вызовы из исполнителя кода идут одновременно; тот, которого codex не дождался в
// очереди, не исполняется, и у каждого вызова в истории один результат.
func TestCodexParallelCalls(t *testing.T) {
	t.Parallel()
	late := cxCall("exec-late", "write_file", `{"path":"late.txt","content":"x"}`)
	late.After, late.GiveUp = 300*time.Millisecond, 300*time.Millisecond
	calls := []codextest.AppCall{cxCall("exec-slow", "terminal", `{"command":"sleep 2"}`), late}
	for i := range 4 {
		calls = append(calls, cxCall(fmt.Sprintf("exec-%d", i), "read_file", `{"path":"a.txt"}`))
	}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Calls: calls, Parallel: true}, codextest.Reply{Text: "Done."})}}, fakeScript{}, nil)
	c.write("a.txt", "alpha")
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAllow))
	if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	want := map[string]int{}
	for _, x := range calls {
		want[x.ID] = 1
	}
	if got := c.results(1); !reflect.DeepEqual(got, want) {
		t.Errorf("результаты: %v", got)
	}
	if _, err := os.Stat(c.path("late.txt")); err == nil {
		t.Error("брошенный вызов исполнен")
	}
	chtContains(t, "история", c.transcript(c.id), "timed out awaiting tools/call")
}

// codex перестал ждать ответа на карточку: она остаётся открытой, а ответ человека —
// единственный результат вызова.
func TestCodexCardLeft(t *testing.T) {
	t.Parallel()
	ask := cxCall("exec-q", "ask_user", clQuestion)
	ask.GiveUp = 300 * time.Millisecond
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{ask}}, codextest.Reply{Text: "never", Hang: true}), cxText("Blue it is."),
	}}, fakeScript{}, nil)
	c.send(c.id, "pick")
	p := c.card(c.id, 1)
	time.Sleep(time.Second)
	if got := c.results(1); len(got) != 0 {
		t.Errorf("результат записан без ответа: %v", got)
	}
	c.must(c.svc.Answer(context.Background(), c.id, p.ID, []chat.Answer{{Text: "blue"}}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if got := c.results(1); got["exec-q"] != 1 {
		t.Errorf("результаты: %v", got)
	}
	chtContains(t, "история", c.transcript(c.id), "blue", "Blue it is.")
}

// Сценарий «Остановка хода диалога»: часть ответа остаётся, сессия не продолжается.
func TestCodexStop(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Text: "Partial answer", Hang: true}), cxText("ok")}}, fakeScript{}, nil)
	c.send(c.id, "go")
	c.wait(c.id, 1, "часть ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta })
	c.must(c.svc.Stop(context.Background(), c.id))
	if got := c.ended(c.id, 1); got.State != history.TurnStopped {
		t.Fatalf("ход: %+v", got)
	}
	chtContains(t, "история", c.transcript(c.id), "Partial")
	rvtTurn(c.chtEnv, c.id, 2, "again", 0)
	if len(c.sent("thread/resume")) != 0 {
		t.Error("после остановки сессия продолжена")
	}
}

// Сбои: «Лимит подписки», «Вход в codex не выполнен», «Список серверов не получен»,
// процесс вышел, codex взялся за свой инструмент.
func TestCodexFailures(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		app  codextest.App
		want []string
	}{
		"limit":  {codextest.App{Turns: []codextest.Turn{{Fail: "You've hit your usage limit."}}}, []string{"codex: You've hit your usage limit."}},
		"login":  {codextest.App{Account: `{"account":null,"requiresOpenaiAuth":true}`}, []string{"codex is not signed in", "codex login"}},
		"config": {codextest.App{ConfigError: true}, []string{"read codex settings"}},
		"exit":   {codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Text: "x", Exit: 3})}}, []string{"codex stopped without a result", "fake codex died"}},
		"own":    {codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Own: "commandExecution"})}}, []string{"commandExecution"}},
	} {
		t.Run(name, func(t *testing.T) {
			c := cxNew(t, tc.app, fakeScript{}, nil)
			got := rvtTurn(c.chtEnv, c.id, 1, "go on", 0)
			if got.State != history.TurnFailed {
				t.Fatalf("ход: %+v", got)
			}
			chtContains(t, "причина", strings.ReplaceAll(got.Reason, os.Args[0], "codex"), tc.want...)
			chtContains(t, "история", c.transcript(c.id), "go on")
			if _, ok, err := c.store.ClaudeLink(context.Background(), c.id); ok || err != nil {
				t.Errorf("связь с сессией осталась: %v, %v", ok, err)
			}
		})
	}
}

// Сценарий «Предел шагов»: и с вызовами fibe, и когда codex ходит к модели без них.
func TestCodexStepLimit(t *testing.T) {
	t.Parallel()
	read := func(id string) codextest.Reply {
		return codextest.Reply{Calls: []codextest.AppCall{cxCall(id, "read_file", `{"path":"a.txt"}`)}}
	}
	for name, turn := range map[string]codextest.Turn{
		"calls":    cxTurn(read("exec-1"), read("exec-2"), codextest.Reply{Text: "never"}),
		"no calls": cxTurn(codextest.Reply{}, codextest.Reply{}, codextest.Reply{}, codextest.Reply{Text: "never", Hang: true}),
	} {
		t.Run(name, func(t *testing.T) {
			c := cxNew(t, codextest.App{Turns: []codextest.Turn{turn}}, fakeScript{}, func(o *chat.Options) { o.MaxSteps = 2 })
			c.write("a.txt", "alpha")
			if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnLimit {
				t.Fatalf("ход: %+v", got)
			}
			rvdAbsent(t, "история", c.transcript(c.id), "never")
		})
	}
}

// Последний разрешённый ответ без вызовов — обычный конец хода.
func TestCodexStepLimitLastReply(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{}, codextest.Reply{Text: "fine"})}}, fakeScript{}, func(o *chat.Options) { o.MaxSteps = 2 })
	if got := rvtTurn(c.chtEnv, c.id, 1, "go", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
}

// Сценарий «Смена модели» в обе стороны: новая сессия с пересказом.
func TestCodexModelChange(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxText("Two.")}}, fakeScript{Runs: [][]fakeStep{{step("One.")}, {step("Three.")}}}, nil)
	ctx := context.Background()
	c.must(c.svc.SetModel(ctx, c.id, "opus"))
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	c.must(c.svc.SetModel(ctx, c.id, "gpt"))
	rvtTurn(c.chtEnv, c.id, 2, "second", 0)
	text, _ := c.input(0)
	chtContains(t, "пересказ для codex", text, "first", "One.", "second")
	c.must(c.svc.SetModel(ctx, c.id, "opus"))
	rvtTurn(c.chtEnv, c.id, 3, "third", 0)
	runs := c.runs()
	if slices.Contains(runs[1].Args, "--resume") {
		t.Errorf("второй запуск claude: %q", runs[1].Args)
	}
	chtContains(t, "пересказ для claude", runs[1].Stdin, "second", "Two.", "third")
}

// Сценарий «Сессия удалена».
func TestCodexLostSession(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{NoResume: true, Turns: []codextest.Turn{cxText("One."), cxText("Two.")}}, fakeScript{}, nil)
	rvtTurn(c.chtEnv, c.id, 1, "first", 0)
	if got := rvtTurn(c.chtEnv, c.id, 2, "second", 0); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if n, m := len(c.sent("thread/resume")), len(c.sent("thread/start")); n != 1 || m != 2 {
		t.Errorf("продолжений %d, новых сессий %d", n, m)
	}
	text, _ := c.input(1)
	chtContains(t, "пересказ", text, "first", "One.", "second")
}

// Откат того, что знает сессия, — новая сессия.
func TestCodexRevert(t *testing.T) {
	t.Parallel()
	write := codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-w", "write_file", `{"path":"a.txt","content":"beta"}`)}}
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(write, codextest.Reply{Text: "Written."}), cxText("Two."), cxText("Three.")}}, fakeScript{}, nil)
	c.write("a.txt", "alpha")
	rvtTurn(c.chtEnv, c.id, 1, "change it", 0)
	if got := c.read("a.txt"); got != "beta" {
		t.Fatalf("файл: %q", got)
	}
	rvtTurn(c.chtEnv, c.id, 2, "second", 0)
	ctx := context.Background()
	pre, err := c.svc.PreviewRevert(ctx, c.id, rvtUser(c.chtEnv, c.id, 1))
	c.must(err)
	_, err = c.svc.Revert(ctx, c.id, rvtUser(c.chtEnv, c.id, 1), history.RevertAll, pre.Files, nil)
	c.must(err)
	rvtTurn(c.chtEnv, c.id, 3, "third", 0)
	if n, m := len(c.sent("thread/resume")), len(c.sent("thread/start")); n != 1 || m != 2 {
		t.Fatalf("продолжений %d, новых сессий %d", n, m)
	}
	text, _ := c.input(2)
	chtContains(t, "пересказ", text, "change it", "Written.", "third")
	rvdAbsent(t, "пересказ", text, "second", "Two.")
}

// Сценарий «Сжатие диалога»: сводка той же моделью без инструментов, дальше — новая сессия.
func TestCodexCompact(t *testing.T) {
	t.Parallel()
	long := cxText(strings.Repeat("word ", 400))
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{long, long, long, long, cxText("SUMMARY of the chat"), cxText("Five.")}}, fakeScript{}, nil)
	for i := 1; i <= 4; i++ {
		rvtTurn(c.chtEnv, c.id, i, fmt.Sprintf("turn %d", i), 0)
	}
	c.must(c.svc.Compact(context.Background(), c.id))
	starts := c.sent("thread/start")
	if len(starts) != 2 {
		t.Fatalf("сессий %d", len(starts))
	}
	var p struct {
		Ephemeral bool
		Config    map[string]json.RawMessage
	}
	c.must(json.Unmarshal(starts[1].Params, &p))
	if _, ok := p.Config["mcp_servers.fibe.url"]; ok || !p.Ephemeral {
		t.Errorf("сводка: %s", starts[1].Params)
	}
	if u := c.open(c.id).Usage; u.PaidTurns != 5 || u.Models[0].InputTokens != 5*84000 {
		t.Errorf("учёт: %+v", u)
	}
	rvtTurn(c.chtEnv, c.id, 5, "fifth", 0)
	if len(c.sent("thread/start")) != 3 {
		t.Error("после сжатия сессия продолжена")
	}
	text, _ := c.input(5)
	chtContains(t, "пересказ", text, "SUMMARY of the chat", "fifth")
}

// Сценарий «Картинка в сообщении»: файл уходит с текстом и удаляется после хода.
func TestCodexImage(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	c := cxNew(t, codextest.App{ReadImages: true, Turns: []codextest.Turn{cxText("red")}}, fakeScript{}, nil)
	data := imgPNG(t, 1)
	c.must(imgSend(c.chtEnv, c.id, "what color?", chat.ImageInput{Name: "shot.png", Data: data}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	text, images := c.input(0)
	if text != "what color?" || len(images) != 1 || filepath.Ext(images[0]) != ".png" {
		t.Fatalf("ввод: %q, %q", text, images)
	}
	seen := c.sent("image")
	if len(seen) != 1 || string(seen[0].Params) != `"`+base64.StdEncoding.EncodeToString(data)+`"` {
		t.Errorf("codex прочитал не ту картинку: %d", len(seen))
	}
	if _, err := os.Stat(images[0]); !os.IsNotExist(err) {
		t.Errorf("временный файл остался: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "fibe-codex-*")); len(left) > 0 {
		t.Errorf("временный каталог остался: %q", left)
	}
}

// Картинка из файла проекта доходит результатом инструмента.
func TestCodexImageFromTool(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{cxCall("exec-i", "read_file", `{"path":"shot.png"}`)}}, codextest.Reply{Text: "red"}),
	}}, fakeScript{}, nil)
	c.write("shot.png", string(imgPNG(t, 3)))
	rvtTurn(c.chtEnv, c.id, 1, "look", 0)
	if a := codextest.Answers(c.log)["exec-i"]; !strings.Contains(a.Text, "[image image/png]") {
		t.Errorf("ответ инструмента: %+v", a)
	}
}

// Сценарий «codex не установлен»: профиль виден недоступным, остальные работают.
func TestCodexMissing(t *testing.T) {
	t.Parallel()
	c := cxNew(t, codextest.App{}, fakeScript{}, nil)
	ctx := context.Background()
	models, err := c.svc.Models(ctx, c.root)
	c.must(err)
	got := map[string]chat.ModelChoice{}
	for _, m := range models {
		got[m.Name] = m
	}
	if m := got["gpt"]; m.Name == "" || !m.Paid || m.Claude || m.WebSearch || m.Unavailable != "" {
		t.Errorf("gpt: %+v", m)
	}
	if m := got["nogpt"]; !strings.Contains(m.Unavailable, "no-codex") {
		t.Errorf("nogpt: %+v", m)
	}
	c.must(c.svc.SetModel(ctx, c.id, "nogpt"))
	if err := c.svc.Send(ctx, c.id, "hi"); err == nil || !strings.Contains(err.Error(), "no-codex") {
		t.Errorf("отправка: %v", err)
	}
	c.must(c.svc.SetModel(ctx, c.id, "local"))
	if got := rvtTurn(c.chtEnv, c.id, 1, "hi", 0); got.State != history.TurnDone {
		t.Errorf("локальная модель: %+v", got)
	}
}
