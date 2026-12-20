package chat_test

// paid-reading-delegation 2.2, 2.3 и 3.1: заметка о поиске по ходу у нативного
// цикла и у Claude/Codex через MCP, запись заметки в историю и итог диалога.
// Хелперы — с префиксом prd. Спека chat-sessions «Напоминание о поиске по ходу»,
// «Вид заметки о поиске», «Доля поиска в итоге диалога».

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// prdNote — точный текст заметки (спека «Вид заметки о поиске»).
const prdNote = "[note: your own reading is paid; hand project investigation to explore, its subagents run on a free local model]"

// prdEnv — диалог с платным стендовым профилем и бесплатным субагентом поиска.
func prdEnv(t *testing.T, st *chtStand, options func(*chat.Options)) *chtEnv {
	t.Helper()
	e := chtNew(t, st, options)
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LaneFree},
			"paid":  {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LanePaid},
		}}, nil
	}
	e.restart()
	return e
}

// prdNoExploreEnv — платный профиль без доступного поиска: указаний и заметок нет.
func prdNoExploreEnv(t *testing.T, st *chtStand) *chtEnv {
	t.Helper()
	e := chtNew(t, st, nil)
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "none", Profiles: map[string]config.Profile{
			"paid": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LanePaid},
		}}, nil
	}
	e.restart()
	return e
}

// prdID — имя вызова i (t1…t9); codex его пересобирает в свой журнал.
func prdID(i int) string { return fmt.Sprintf("t%d", i) }

func prdRead(id string) string { return chtCall(id, "read_file", `{"path":"a.txt"}`) }

func prdGrep(id string) string { return chtCall(id, "grep", `{"pattern":"alpha","path":"."}`) }

func prdGlob(id string) string { return chtCall(id, "glob", `{"pattern":"*.txt"}`) }

// prdPaid — диалог платной модели, готовый к ходу.
func prdPaid(t *testing.T, e *chtEnv) string {
	t.Helper()
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "paid"))
	return id
}

// prdResult — результат вызова из истории диалога.
type prdResult struct {
	text   string
	isErr  bool
	raw    string
	blocks []json.RawMessage // блоки содержимого, если результат — массив
}

// prdResults — результаты всех вызовов диалога по id вызова.
func prdResults(t *testing.T, e *chtEnv, sid string) map[string]prdResult {
	t.Helper()
	out := map[string]prdResult{}
	for _, m := range e.open(sid).Messages {
		var blocks []json.RawMessage
		if json.Unmarshal(m.Content, &blocks) != nil {
			continue
		}
		for _, raw := range blocks {
			var b struct {
				Type      string          `json:"type"`
				ToolUseID string          `json:"tool_use_id"`
				Content   json.RawMessage `json:"content"`
				IsError   bool            `json:"is_error"`
			}
			if json.Unmarshal(raw, &b) != nil || b.Type != "tool_result" {
				continue
			}
			r := prdResult{isErr: b.IsError, raw: string(raw)}
			var text string
			switch {
			case json.Unmarshal(b.Content, &text) == nil:
				r.text = text
			default:
				var inner []json.RawMessage
				if json.Unmarshal(b.Content, &inner) != nil {
					continue
				}
				r.blocks = inner
				for _, x := range inner {
					var tb struct{ Type, Text string }
					if json.Unmarshal(x, &tb) == nil && tb.Type == "text" {
						r.text += tb.Text + "\n"
					}
				}
			}
			out[b.ToolUseID] = r
		}
	}
	return out
}

// prdWantNote — заметка у результата r4 и только там, где ждут.
func prdWantNote(t *testing.T, what string, res map[string]prdResult, want map[string]bool) {
	t.Helper()
	for id, w := range want {
		r, ok := res[id]
		if !ok {
			t.Fatalf("%s: нет результата %s", what, id)
		}
		got := strings.Contains(r.raw, prdNote)
		if got != w {
			t.Errorf("%s: результат %s заметка %v, нужно %v:\n%s", what, id, got, w, r.raw)
		}
	}
}

// Сценарии «Четвёртый вызов чтения», «Повтор» и «Заметка в истории» (2.2):
// заметка на 4-м и 8-м вызовах, продолжение диалога видит её в истории.
func TestPaidReadNoteFourthCall(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4")),
		chtCalls(prdRead("r5"), prdRead("r6"), prdRead("r7"), prdRead("r8")),
		chtText("Done."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	res := prdResults(t, e, id)
	want := map[string]bool{"r1": false, "r2": false, "r3": false, "r4": true,
		"r5": false, "r6": false, "r7": false, "r8": true}
	prdWantNote(t, "заметка", res, want)
	// Модель видит тот же результат с заметкой (второй запрос).
	if len(st.all()) < 2 || !strings.Contains(chtBody(st.all()[1]), prdNote) {
		t.Errorf("продолжение без заметки: %.400s", chtBody(st.all()[1]))
	}
}

// Сценарии «Несколько вызовов сразу» и «Новый ход» (2.2): номер даётся атомарно
// при начале, заметку получает ровно один из started-first вызовов; счёт
// обнуляется с новым ходом.
func TestPaidReadNoteResetAndParallelStart(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3")),
		chtCalls(prdGrep("g4"), prdGlob("g5")),
		chtText("Done."),
		chtCalls(prdRead("r6")),
		chtText("More."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.ended(id, 1)
	e.send(id, "и ещё")
	e.ended(id, 2)
	res := prdResults(t, e, id)
	prdWantNote(t, "заметка", res, map[string]bool{"r1": false, "r2": false, "r3": false, "g4": true, "g5": false, "r6": false})
}

// Сценарий «Команда не из списка чтения» (2.1, 2.2): cat, git status и ls —
// чтение, go test — нет; заметку получает четвёртое чтение.
func TestPaidReadNoteTerminalClassification(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("c1", "cat a.txt"), chtTerminal("c2", "git status"), chtTerminal("c3", "ls"), chtTerminal("c4", "go test ./...")),
		chtCalls(prdRead("r5")),
		chtText("Done."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	res := prdResults(t, e, id)
	prdWantNote(t, "заметка", res, map[string]bool{"c1": false, "c2": false, "c3": false, "c4": false, "r5": true})
}

// Сценарий «Вызов с ошибкой» (2.2): результат ошибки сохраняет текст и получает
// заметку после него.
func TestPaidReadNoteError(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), chtCall("r4", "read_file", `{"path":"no.txt"}`)),
		chtText("Done."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.ended(id, 1)
	r := prdResults(t, e, id)["r4"]
	if !r.isErr || !strings.Contains(r.raw, prdNote) {
		t.Errorf("результат ошибки: %+v", r)
	}
}

// Сценарий «Результат-картинка» (2.2): картинка остаётся, заметка идёт отдельным
// текстовым блоком после неё, и так же в запросе к модели.
func TestPaidReadNoteImage(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), chtCall("r4", "read_file", `{"path":"ui/shot.png"}`)),
		chtText("Done."),
	))
	e := prdEnv(t, st, nil)
	imgDir(t, e, "ui")
	e.write("ui/shot.png", string(imgPNG(t, 4)))
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.ended(id, 1)
	r := prdResults(t, e, id)["r4"]
	var image, note = -1, -1
	for i, b := range r.blocks {
		var x struct{ Type, Text string }
		if json.Unmarshal(b, &x) != nil {
			continue
		}
		switch {
		case x.Type == "image":
			image = i
		case x.Type == "text" && strings.TrimSpace(x.Text) == prdNote:
			note = i
		}
	}
	if image < 0 || note <= image {
		t.Errorf("блоки результата: картинка %d, заметка %d:\n%s", image, note, r.raw)
	}
	// В запросе к модели — и картинка, и та же заметка.
	if len(st.all()) < 2 {
		t.Fatalf("запросов %d", len(st.all()))
	}
	images, _ := imgCount(t, st.all()[1])
	if len(images) != 1 || !strings.Contains(chtBody(st.all()[1]), prdNote) {
		t.Errorf("запрос: картинок %d", len(images))
	}
}

// Сценарий «Бесплатный оркестратор или поиск не объявлен» (2.2) и «Только
// бесплатные ходы», «4/0 без explore» (3.1).
func TestPaidReadNoteAbsent(t *testing.T) {
	t.Parallel()
	steps := chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4")),
		chtText("Done."),
	)
	// Бесплатная модель: ни заметок, ни счёта.
	e := prdEnv(t, chtNewStand(t, steps), nil)
	e.write("a.txt", "alpha")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "local"))
	e.send(id, "читай")
	e.ended(id, 1)
	prdWantNote(t, "бесплатный", prdResults(t, e, id), map[string]bool{"r1": false, "r2": false, "r3": false, "r4": false})
	if u := e.open(id).Usage; u.PaidReads != 0 || u.PaidExploreTasks != 0 {
		t.Errorf("бесплатный итог: %+v", u)
	}
	// Платный без объявленного поиска: заметок нет, чтения в итоге есть.
	e2 := prdNoExploreEnv(t, chtNewStand(t, steps))
	e2.write("a.txt", "alpha")
	id2 := prdPaid(t, e2)
	e2.send(id2, "читай")
	e2.ended(id2, 1)
	prdWantNote(t, "без поиска", prdResults(t, e2, id2), map[string]bool{"r1": false, "r2": false, "r3": false, "r4": false})
	if u := e2.open(id2).Usage; u.PaidReads != 4 || u.PaidExploreTasks != 0 {
		t.Errorf("итог без поиска: %+v", u)
	}
}

// Сценарий «Итог чтения» и «Сорванное поручение» (3.1): 10 чтений и одно поручение
// из двух задач дают 10 и 2, чем бы задачи ни закончились.
func TestPaidUsageTotalsExplore(t *testing.T) {
	t.Parallel()
	for name, fail := range map[string]bool{"обе задачи": false, "срыв поручения": true} {
		t.Run(name, func(t *testing.T) {
			x := &agtExplorer{run: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				if fail && strings.Contains(req.Prompt, "Б") {
					return executor.ExecResult{}, errors.New("сбой по сроку")
				}
				return executor.ExecResult{ResultText: "ответ на: " + req.Prompt, InputTokens: 5, OutputTokens: 2}, nil
			}}
			st := chtNewStand(t, chtSteps(
				chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4")),
				chtCalls(agtExplore("e1", "А", "Б")),
				chtCalls(prdRead("r5"), prdRead("r6"), prdRead("r7"), prdRead("r8")),
				chtCalls(prdRead("r9"), prdRead("r10")),
				chtText("Done."),
			))
			e := prdEnv(t, st, agtUse(x))
			e.write("a.txt", "alpha")
			id := prdPaid(t, e)
			e.send(id, "читай")
			if got := e.ended(id, 1); got.State != history.TurnDone {
				t.Fatalf("ход: %+v", got)
			}
			u := e.open(id).Usage
			if u.PaidReads != 10 || u.PaidExploreTasks != 2 {
				t.Errorf("%s: итог %+v, нужно 10 и 2", name, u)
			}
		})
	}
}

// Сценарий «Поручение не запущено» (3.1): стенд поиска не отвечает, субагент не
// запускался — поручений нет; чтения считаются.
func TestPaidUsageExploreNotLaunched(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), agtExplore("e1", "А")),
		chtText("Done."),
	))
	e := prdEnv(t, st, agtUse(&agtExplorer{}))
	// Поиск смотрит в мёртвый адрес без модели: поручение вернётся с причиной,
	// строка субагента не появится.
	load := e.load
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := load(repo)
		if err == nil {
			cfg.Profiles["local"] = config.Profile{Kind: config.KindLocalStand, BaseURL: "http://127.0.0.1:1", Lane: config.LaneFree}
		}
		return cfg, err
	}
	e.restart()
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.ended(id, 1)
	u := e.open(id).Usage
	if u.PaidReads != 2 || u.PaidExploreTasks != 0 {
		t.Errorf("итог: %+v, нужно 2 и 0", u)
	}
	if agents := e.open(id).Agents; len(agents) != 1 {
		t.Errorf("субагенты: %+v", agents)
	}
}

// Сценарий «Остановленный ход» (3.1): итог видит записанные в историю вызовы и
// не видит остановленных.
func TestPaidUsageStoppedTurn(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4")),
		chtText("Done."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.wait(id, 1, "первый результат", func(ev chat.Event) bool {
		return ev.Kind == chat.EventMessage && ev.Message.Role == "user" && strings.Contains(string(ev.Message.Content), `"tool_result"`)
	})
	e.must(e.svc.Stop(context.Background(), id))
	if got := e.ended(id, 1); got.State != history.TurnStopped {
		t.Fatalf("ход: %+v", got)
	}
	recorded := strings.Count(e.transcript(id), `"tool_use"`)
	if recorded == 0 {
		t.Fatal("ни один вызов не записан")
	}
	if u := e.open(id).Usage; u.PaidReads != recorded {
		t.Errorf("итог остановленного хода: %d, записано %d", u.PaidReads, recorded)
	}
}

// Сценарий «Откат» (3.1): откат к первому сообщению итог не уменьшает.
func TestPaidUsageRevert(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4")),
		chtText("Done."),
		chtText("Снова."),
	))
	e := prdEnv(t, st, nil)
	e.write("a.txt", "alpha")
	id := prdPaid(t, e)
	e.send(id, "читай")
	e.ended(id, 1)
	e.send(id, "ещё")
	e.ended(id, 2)
	before := e.open(id).Usage
	if before.PaidReads != 4 || before.PaidExploreTasks != 0 {
		t.Fatalf("итог до отката: %+v", before)
	}
	ctx := context.Background()
	res, err := e.svc.Revert(ctx, id, rvtUser(e, id, 0), history.RevertDialog, nil, nil)
	if err != nil || res.Revert.State != history.RevertDone {
		t.Fatalf("откат: %+v %v", res, err)
	}
	after := e.open(id).Usage
	if after.PaidReads != 4 || after.PaidExploreTasks != 0 {
		t.Errorf("итог после отката: %+v", after)
	}
}

// Сценарий «Итог совпадает со счётом хода» на Claude (2.3, 3.1): заметку
// получает 8-й вызов, ход кончается после 9-го — итог сообщает 9 чтений.
func TestPaidReadNoteClaude(t *testing.T) {
	t.Parallel()
	var calls []fakeCall
	for i := 1; i <= 9; i++ {
		calls = append(calls, call(prdID(i), "read_file", `{"path":"a.txt"}`))
	}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("Reading.", calls...), step("Done.")}}}, nil)
	c.write("a.txt", "alpha")
	c.send(c.id, "читай")
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	for i := 1; i <= 9; i++ {
		id := prdID(i)
		r, ok := c.result(id)
		if !ok {
			t.Fatalf("нет результата %s", id)
		}
		if want := i%4 == 0; strings.Contains(r.Result, prdNote) != want {
			t.Errorf("результат %s: %+v", id, r)
		}
	}
	chtContains(t, "история", c.transcript(c.id), prdNote)
	if u := c.open(c.id).Usage; u.PaidReads != 9 || u.PaidExploreTasks != 0 {
		t.Errorf("итог: %+v, нужно 9 и 0", u)
	}
}

// Сценарий «Результат-картинка» на Claude (2.3): заметка приходит вместе с
// результатом после него, ошибка и картинка сохраняются.
func TestPaidReadNoteClaudeImage(t *testing.T) {
	t.Parallel()
	calls := []fakeCall{call("t1", "read_file", `{"path":"a.txt"}`), call("t2", "read_file", `{"path":"a.txt"}`),
		call("t3", "read_file", `{"path":"a.txt"}`), call("t4", "read_file", `{"path":"ui/shot.png"}`)}
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{step("Reading.", calls...), step("Done.")}}}, nil)
	c.write("a.txt", "alpha")
	imgDir(t, c.chtEnv, "ui")
	c.write("ui/shot.png", string(imgPNG(t, 5)))
	c.send(c.id, "читай")
	c.ended(c.id, 1)
	r, ok := c.result("t4")
	if !ok || r.IsError {
		t.Fatalf("результат: %+v %v", r, ok)
	}
	iNote, iImage := strings.Index(r.Result, prdNote), strings.Index(r.Result, "ui/shot.png")
	if iNote < 0 || iImage < 0 || iNote < iImage {
		t.Errorf("заметка после результата: %+v", r)
	}
	chtContains(t, "история", c.transcript(c.id), prdNote)
}

// Сценарии «Несколько вызовов сразу» и «Итог совпадает со счётом хода» на Codex
// (2.3, 3.1): параллельные вызовы дают заметку ровно одному; последовательные —
// 8-му; итог совпадает со записанными вызовами.
func TestPaidReadNoteCodex(t *testing.T) {
	t.Parallel()
	t.Run("параллельные", func(t *testing.T) {
		var calls []codextest.AppCall
		for i := 1; i <= 8; i++ {
			calls = append(calls, cxCall(prdID(i), "read_file", `{"path":"a.txt"}`))
		}
		c := cxNew(t, codextest.App{Turns: []codextest.Turn{cxTurn(codextest.Reply{Calls: calls, Parallel: true}, codextest.Reply{Text: "Done."})}}, fakeScript{}, nil)
		c.write("a.txt", "alpha")
		c.send(c.id, "читай")
		if got := c.ended(c.id, 1); got.State != history.TurnDone {
			t.Fatalf("ход: %+v", got)
		}
		noted := 0
		for _, a := range codextest.Answers(c.log) {
			if strings.Contains(a.Text, prdNote) {
				noted++
			}
		}
		if noted != 2 {
			t.Errorf("заметок %d, нужно две", noted)
		}
		if u := c.open(c.id).Usage; u.PaidReads != 8 || u.PaidExploreTasks != 0 {
			t.Errorf("итог: %+v, нужно 8 и 0", u)
		}
	})
}

// Сценарий «Итог совпадает со счётом хода» на платной модели kind: api (3.1).
func TestPaidReadNoteAPI(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(prdRead("r1"), prdRead("r2"), prdRead("r3"), prdRead("r4"), prdRead("r5"),
			prdRead("r6"), prdRead("r7"), prdRead("r8"), prdRead("r9")),
		chtText("Done."),
	))
	e := chtNew(t, st, func(o *chat.Options) { o.Keys = apiKeys(t, apiOrigin(t, st.url), "sk-prd") })
	e.load = func(string) (*config.Config, error) {
		return &config.Config{DefaultLocal: "local", Profiles: map[string]config.Profile{
			"local": {Kind: config.KindLocalStand, BaseURL: st.url, Model: "qwen-test", Lane: config.LaneFree},
			"api":   {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: st.url, Model: "qwen-test", Lane: config.LanePaid},
		}}, nil
	}
	e.restart()
	e.write("a.txt", "alpha")
	id := e.create()
	e.must(e.svc.SetModel(context.Background(), id, "api"))
	e.send(id, "читай")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	res := prdResults(t, e, id)
	want := map[string]bool{"r1": false, "r2": false, "r3": false, "r4": true,
		"r5": false, "r6": false, "r7": false, "r8": true, "r9": false}
	prdWantNote(t, "заметка", res, want)
	if u := e.open(id).Usage; u.PaidReads != 9 || u.PaidExploreTasks != 0 {
		t.Errorf("итог: %+v, нужно 9 и 0", u)
	}
}
