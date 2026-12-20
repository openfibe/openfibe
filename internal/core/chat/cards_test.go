package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func chtCommandCard(t *testing.T, p history.Pending) chat.CommandCard {
	t.Helper()
	var c chat.CommandCard
	if err := json.Unmarshal(p.Payload, &c); err != nil || p.Kind != history.PendingCommand {
		t.Fatalf("карточка команды: %+v, %v", p, err)
	}
	return c
}

// Сценарии «Команда не из списка» и «Похожая команда».
func TestChatCommandDecisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("t1", "echo one >> log")),
		chtCalls(chtTerminal("t2", "echo one >> log")),
		chtCalls(chtTerminal("t3", "echo one >> log")),
		chtCalls(chtTerminal("t4", "echo one >> log && echo two >> log")),
		chtText("всё"),
		chtCalls(chtTerminal("t5", "echo one >> log")),
		chtText("всё"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "работай")
	p := e.card(id, 1)
	if c := chtCommandCard(t, p); c.Command != "echo one >> log" || c.ToolUseID != "t1" || len(c.Secrets) != 0 {
		t.Errorf("карточка: %+v", c)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(e.path("log")); err == nil {
		t.Fatal("команда исполнилась до решения")
	}
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}))
	if err := e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("второе решение: %v", err)
	}
	p = e.card(id, 2) // «один раз» — следующий такой же вызов снова спрашивает
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true, Always: true}))
	p = e.card(id, 3) // t3 прошёл без вопроса, t4 только похож
	if c := chtCommandCard(t, p); c.ToolUseID != "t4" {
		t.Fatalf("третья карточка: %+v", c)
	}
	e.must(e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}))
	e.ended(id, 1)
	e.send(id, "ещё")
	e.ended(id, 2) // «всегда» действует и в следующем ходе
	if got := e.read("log"); got != "one\none\none\none\ntwo\none\n" {
		t.Errorf("исполнено: %q", got)
	}
	if n := len(e.open(id).Pending); n != 0 {
		t.Errorf("открытых карточек %d", n)
	}
}

func TestChatAlwaysIsPerDialogue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		if strings.Contains(r.last(), "tool_result") {
			return chtText("всё")
		}
		return chtCalls(chtTerminal("t", "echo one >> log"))
	})
	e := chtNew(t, st, nil)
	a, b := e.create(), e.create()
	e.send(a, "работай")
	e.must(e.svc.Decide(ctx, a, e.card(a, 1).ID, chat.Decision{Allow: true, Always: true}))
	e.ended(a, 1)
	e.send(b, "работай")
	p := e.card(b, 1)
	if err := e.svc.Decide(ctx, a, p.ID, chat.Decision{Allow: true}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("карточка чужого диалога: %v", err)
	}
	// Отказ с Always ничего не запоминает.
	e.must(e.svc.Decide(ctx, b, p.ID, chat.Decision{Always: true}))
	e.ended(b, 1)
	e.send(b, "снова")
	e.card(b, 2)
	e.must(e.svc.Stop(ctx, b))
}

// Сценарии «Отказ с пояснением» и «Команда называет файл секрета».
func TestChatCommandRejected(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "touch made; node --env-file=.env app.js")), chtText("понял")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "работай")
	p := e.card(id, 1)
	if c := chtCommandCard(t, p); len(c.Secrets) != 1 || c.Secrets[0] != ".env" {
		t.Errorf("предупреждение о секрете: %+v", c)
	}
	e.must(e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Comment: "используй pnpm"}))
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Errorf("ход: %+v", got)
	}
	chtContains(t, "результат", st.all()[1].last(), "rejected", "используй pnpm", `"is_error":true`)
	if _, err := os.Stat(e.path("made")); err == nil {
		t.Error("отклонённая команда исполнилась")
	}
}

// Сценарий «Команда, которой нужна сеть».
func TestChatGoModAsks(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(chtTerminal("t0", "ls"), chtTerminal("t1", "go mod tidy")))), nil)
	id := e.create()
	e.send(id, "работай")
	if c := chtCommandCard(t, e.card(id, 1)); c.Command != "go mod tidy" {
		t.Errorf("карточка: %+v", c)
	}
	e.must(e.svc.Stop(context.Background(), id))
	state := e.open(id)
	if len(state.Pending) != 0 || state.Turns[0].State != history.TurnStopped {
		t.Errorf("после остановки: %+v", state)
	}
	e.wait(id, 1, "закрытие карточки", func(ev chat.Event) bool { return ev.Kind == chat.EventResolved })
}

// Сценарий «Перезапуск во время ожидания решения».
func TestChatRestartDuringCommandCard(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps(chtCalls(chtTerminal("t1", "touch made; true")))), nil)
	id := e.create()
	e.send(id, "работай")
	p := e.card(id, 1)
	e.restart()
	state := e.open(id)
	if state.Turns[0].State != history.TurnInterrupted || len(state.Pending) != 0 {
		t.Errorf("после запуска: %+v", state)
	}
	if err := e.svc.Decide(context.Background(), id, p.ID, chat.Decision{Allow: true}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("решение после запуска: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(e.path("made")); err == nil {
		t.Error("команда исполнилась после перезапуска")
	}
}

const chtThreeQuestions = `{"questions":[
	{"question":"Что вернуть?","kind":"single","options":[{"label":"ошибку","description":"как везде","recommended":true},{"label":"ноль"}]},
	{"question":"Где чинить?","kind":"multi","options":[{"label":"api"},{"label":"cli"},{"label":"db"}]},
	{"question":"Как назвать?","kind":"text"}]}`

// Сценарии «Один вариант или свой ответ», «Несколько вариантов», «Несколько вопросов сразу».
func TestChatQuestions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "write_file", `{"path":"a","content":"1"}`), chtCall("t2", "ask_user", chtThreeQuestions),
			chtCall("t3", "write_file", `{"path":"b","content":"2"}`)),
		chtText("понял"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "почини")
	p := e.card(id, 1)
	var c chat.QuestionCard
	if err := json.Unmarshal(p.Payload, &c); err != nil || p.Kind != history.PendingQuestion || c.ToolUseID != "t2" || len(c.Questions) != 3 ||
		!c.Questions[0].Options[0].Recommended || c.Questions[0].Options[0].Description != "как везде" || c.Questions[2].Kind != chat.QuestionText {
		t.Fatalf("карточка: %s, %v", p.Payload, err)
	}
	if err := e.svc.Decide(ctx, id, p.ID, chat.Decision{Allow: true}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("решение о команде по карточке вопроса: %v", err)
	}
	for name, bad := range map[string][]chat.Answer{
		"два ответа из трёх":       {{Selected: []int{0}}, {Selected: []int{0}}},
		"третий пуст":              {{Selected: []int{0}}, {Selected: []int{0}}, {Text: " "}},
		"два варианта у single":    {{Selected: []int{0, 1}}, {Selected: []int{0}}, {Text: "x"}},
		"вариант и текст у single": {{Selected: []int{0}, Text: "x"}, {Selected: []int{0}}, {Text: "x"}},
		"нет такого варианта":      {{Selected: []int{2}}, {Selected: []int{0}}, {Text: "x"}},
		"отрицательный":            {{Selected: []int{-1}}, {Selected: []int{0}}, {Text: "x"}},
		"вариант дважды":           {{Selected: []int{0}}, {Selected: []int{1, 1}}, {Text: "x"}},
	} {
		if err := e.svc.Answer(ctx, id, p.ID, bad); err == nil {
			t.Errorf("ответ принят: %s", name)
		}
	}
	time.Sleep(100 * time.Millisecond)
	state := e.open(id)
	if len(state.Pending) != 1 || state.Turns[0].State != history.TurnRunning || len(st.all()) != 1 || e.read("a") != "1" {
		t.Fatalf("ожидание ответа: %+v", state)
	}
	if _, err := os.Stat(e.path("b")); err == nil {
		t.Error("вызов после вопроса исполнен до ответа")
	}
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "свой ответ"}, {Selected: []int{0, 2}, Text: "и тесты"}, {Text: "limiter"}}))
	if err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "a"}, {Text: "b"}, {Text: "c"}}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("второй ответ: %v", err)
	}
	if got := e.ended(id, 1); got.State != history.TurnDone || e.read("b") != "2" {
		t.Fatalf("ход после ответа: %+v, b=%s", got, e.read("b"))
	}
	var results []struct {
		ToolUseID string `json:"tool_use_id"`
		Content   string `json:"content"`
	}
	raw, _ := json.Marshal(st.all()[1].Messages[2].Content)
	if err := json.Unmarshal(raw, &results); err != nil || len(results) != 3 || results[1].ToolUseID != "t2" {
		t.Fatalf("результаты: %s, %v", raw, err)
	}
	want := `{"answers":[{"question":"Что вернуть?","text":"свой ответ"},{"question":"Где чинить?","selected":["api","db"],"text":"и тесты"},{"question":"Как назвать?","text":"limiter"}]}`
	if results[1].Content != want {
		t.Errorf("ответ модели: %s\nнужно: %s", results[1].Content, want)
	}
}

// Сценарий «Отказ отвечать».
func TestChatQuestionDeclined(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("t1", "ask_user", chtThreeQuestions)), chtText("ок")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "почини")
	p := e.card(id, 1)
	e.send(id, "в очереди")
	e.must(e.svc.Reject(ctx, id, p.ID))
	if got := e.ended(id, 1); got.State != history.TurnStopped || got.Reason == "" {
		t.Errorf("ход: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if state := e.open(id); len(state.Pending) != 0 || len(state.Queue) != 1 || len(st.all()) != 1 {
		t.Errorf("после отказа: %+v, запросов %d", state, len(st.all()))
	}
	e.send(id, "тогда сам")
	e.ended(id, 2)
	chtContains(t, "следующий запрос", st.all()[1].last(), "declined to answer", `"is_error":true`, "тогда сам")
}

// Сценарий «Перезапуск во время вопроса».
func TestChatQuestionSurvivesRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("t1", "ask_user", `{"questions":[{"question":"Как?","kind":"text"}]}`), chtCall("t2", "write_file", `{"path":"b","content":"2"}`)),
		chtText("понял"), chtText("дальше")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "почини")
	e.card(id, 1)
	e.restart()
	state := e.open(id)
	if len(state.Pending) != 1 || state.Turns[0].State != history.TurnRunning {
		t.Fatalf("после запуска: %+v", state)
	}
	// Сообщение при ждущем ходе идёт в очередь, а не обгоняет ответ.
	e.send(id, "и ещё")
	if len(st.all()) != 1 {
		t.Error("запрос ушёл без ответа")
	}
	e.must(e.svc.Answer(ctx, id, state.Pending[0].ID, []chat.Answer{{Text: "так"}}))
	if got := e.ended(id, 1); got.State != history.TurnDone || e.read("b") != "2" {
		t.Errorf("ход после ответа: %+v", got)
	}
	e.ended(id, 2)
	reqs := st.all()
	if len(reqs[1].Messages) != 3 || !strings.Contains(string(reqs[1].Messages[0].Content[0]), "почини") {
		t.Errorf("прежнее содержание потеряно: %+v", reqs[1].Messages)
	}
	chtContains(t, "очередь", reqs[2].last(), "и ещё")
}

func TestChatStopWhileQuestionWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("t1", "ask_user", chtThreeQuestions)), chtText("ок")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "почини")
	p := e.card(id, 1)
	e.must(e.svc.Stop(ctx, id))
	if state := e.open(id); len(state.Pending) != 0 || state.Turns[0].State != history.TurnStopped {
		t.Errorf("после остановки: %+v", state)
	}
	if err := e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Text: "a"}, {Text: "b"}, {Text: "c"}}); !errors.Is(err, history.ErrNotFound) {
		t.Errorf("ответ после остановки: %v", err)
	}
	e.send(id, "дальше")
	e.ended(id, 2)
	chtContains(t, "следующий запрос", st.all()[1].last(), `"t1"`, "interrupted", "дальше")
}

func TestChatBadQuestionsGoBackToModel(t *testing.T) {
	t.Parallel()
	two := `"options":[{"label":"a"},{"label":"b"}]`
	for name, input := range map[string]string{
		"не объект":          `[]`,
		"нет вопросов":       `{"questions":[]}`,
		"пять вопросов":      `{"questions":[` + strings.Repeat(`{"question":"q","kind":"text"},`, 4) + `{"question":"q","kind":"text"}]}`,
		"пустой текст":       `{"questions":[{"question":" ","kind":"text"}]}`,
		"неизвестный вид":    `{"questions":[{"question":"q","kind":"radio",` + two + `}]}`,
		"один вариант":       `{"questions":[{"question":"q","kind":"single","options":[{"label":"a"}]}]}`,
		"варианты у text":    `{"questions":[{"question":"q","kind":"text",` + two + `}]}`,
		"одинаковые":         `{"questions":[{"question":"q","kind":"multi","options":[{"label":"a"},{"label":" a "}]}]}`,
		"пустой вариант":     `{"questions":[{"question":"q","kind":"multi","options":[{"label":"a"},{"label":""}]}]}`,
		"два рекомендуемых":  `{"questions":[{"question":"q","kind":"single","options":[{"label":"a","recommended":true},{"label":"b","recommended":true}]}]}`,
		"второй вопрос плох": `{"questions":[{"question":"q","kind":"text"},{"question":"q","kind":"single"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			st := chtNewStand(t, chtSteps(chtCalls(chtCall("t1", "ask_user", input)), chtText("ок")))
			e := chtNew(t, st, nil)
			id := e.create()
			e.send(id, "раз")
			if got := e.ended(id, 1); got.State != history.TurnDone {
				t.Fatalf("ход: %+v", got)
			}
			chtContains(t, "результат", st.all()[1].last(), "ask_user", `"is_error":true`)
		})
	}
}

// Сценарий «Ожидание человека не держит очередь».
func TestChatWaitingHumanDoesNotBlockCopy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		first := string(r.Messages[0].Content[0])
		switch {
		case strings.Contains(r.last(), "tool_result"):
			return chtText("всё")
		case strings.Contains(first, "спроси"):
			return chtCalls(chtCall("q", "ask_user", chtThreeQuestions))
		case strings.Contains(first, "команда"):
			return chtCalls(chtTerminal("c", "echo one >> log"))
		}
		return chtCalls(chtCall("w", "write_file", `{"path":"made","content":"x"}`))
	})
	e := chtNew(t, st, nil)
	question, command, writer := e.create(), e.create(), e.create()
	e.send(question, "спроси")
	e.card(question, 1)
	e.send(command, "команда")
	p := e.card(command, 1)
	e.send(writer, "пиши")
	if got := e.ended(writer, 1); got.State != history.TurnDone || e.read("made") != "x" {
		t.Errorf("третий диалог: %+v", got)
	}
	e.must(e.svc.Decide(ctx, command, p.ID, chat.Decision{Allow: true}))
	e.ended(command, 1)
	if e.read("log") != "one\n" {
		t.Errorf("команда после решения: %s", e.read("log"))
	}
}

// Сценарий «Два диалога в одном проекте»: изменяющие инструменты идут по одному.
func TestChatCopyIsSerialized(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const command = "if [ -e busy ]; then echo overlap >> log; fi; touch busy; sleep 0.3; rm busy; echo ran >> log"
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		if strings.Contains(r.last(), "tool_result") {
			return chtText("всё")
		}
		return chtCalls(chtTerminal("c", command))
	})
	e := chtNew(t, st, nil)
	ids := []string{e.create(), e.create(), e.create()}
	for _, id := range ids {
		e.send(id, "работай")
	}
	for _, id := range ids {
		e.must(e.svc.Decide(ctx, id, e.card(id, 1).ID, chat.Decision{Allow: true}))
	}
	for _, id := range ids {
		if got := e.ended(id, 1); got.State != history.TurnDone {
			t.Errorf("ход: %+v", got)
		}
	}
	if got := e.read("log"); got != "ran\nran\nran\n" {
		t.Errorf("команды пересеклись: %q", got)
	}
}

// Остановка прерывает и ожидание чужой команды.
func TestChatStopWhileCopyIsBusy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
		if strings.Contains(string(r.Messages[0].Content[0]), "долго") {
			return chtCalls(chtTerminal("c", "touch began; sleep 20"))
		}
		return chtCalls(chtCall("w", "write_file", `{"path":"made","content":"x"}`))
	})
	e := chtNew(t, st, nil)
	long, short := e.create(), e.create()
	e.send(long, "долго")
	e.must(e.svc.Decide(ctx, long, e.card(long, 1).ID, chat.Decision{Allow: true}))
	for start := time.Now(); e.read("began") != ""; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > chtWait {
			t.Fatal("команда не началась")
		}
	}
	e.send(short, "пиши")
	e.wait(short, 1, "ответ модели", func(ev chat.Event) bool { return ev.Kind == chat.EventMessage && ev.Message.Role == "assistant" })
	time.Sleep(200 * time.Millisecond)
	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	e.must(e.svc.Stop(stopCtx, short))
	if _, err := os.Stat(e.path("made")); err == nil {
		t.Error("правка прошла мимо замка")
	}
	e.must(e.svc.Stop(ctx, long))
}

// Сценарий «Запись в .fibe» (add-gui 3.0): запрет без карточки, под любым именем.
func TestChatFibeWriteForbidden(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(
		chtCalls(chtCall("w1", "write_file", `{"path":".fibe/profiles.yaml","content":"default_local: evil\n"}`),
			chtCall("w2", "write_file", `{"path":".FIBE/profiles.yaml","content":"default_local: evil\n"}`)),
		chtText("понял"),
	))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "работай")
	e.ended(id, 1)
	chtContains(t, "результат", st.all()[1].last(), "writing to .fibe is forbidden in a chat", `"is_error":true`)
	if n := strings.Count(st.all()[1].last(), "writing to .fibe is forbidden"); n != 2 {
		t.Errorf("отказов %d: %s", n, st.all()[1].last())
	}
	if len(e.open(id).Pending) != 0 {
		t.Error("карточка без нужды")
	}
	for _, p := range []string{".fibe", ".FIBE"} {
		if _, err := os.Stat(e.path(p)); err == nil {
			t.Errorf("создан %s", p)
		}
	}
}
