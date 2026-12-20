package chat_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// chtLong — вывод, который первая ступень сжатия вырезает.
func chtLong(word string) string { return strings.Repeat(word+" ", 400) }

func chtBody(r chtRequest) string {
	raw, _ := json.Marshal(r.Messages)
	return string(raw)
}

func chtIsSummary(r chtRequest) bool { return len(r.Tools) == 0 }

// chtPaired — у каждого результата в запросе есть вызов прямо перед ним, роли чередуются.
func chtPaired(t *testing.T, r chtRequest) {
	t.Helper()
	calls := map[string]bool{}
	for i, m := range r.Messages {
		if want := []string{"user", "assistant"}[i%2]; m.Role != want {
			t.Errorf("сообщение %d: роль %s", i, m.Role)
		}
		next := map[string]bool{}
		for _, b := range m.Content {
			var x struct {
				Type, ID  string
				ToolUseID string `json:"tool_use_id"`
			}
			_ = json.Unmarshal(b, &x)
			switch x.Type {
			case "tool_use":
				next[x.ID] = true
			case "tool_result":
				if !calls[x.ToolUseID] {
					t.Errorf("результат %s без вызова", x.ToolUseID)
				}
				delete(calls, x.ToolUseID)
			}
		}
		if len(calls) > 0 && m.Role == "user" {
			t.Errorf("вызовы без результата: %v", calls)
		}
		calls = next
	}
}

func chtCompactions(e *chtEnv, id string) int {
	e.t.Helper()
	return len(e.open(id).Compactions)
}

// Сценарии «После ответа модели», «Данных ещё нет», «Окно неизвестно».
func TestChatContextUse(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtReply{blocks: chtText("ок").blocks, input: 83993}))
	e := chtNew(t, st, nil)
	e.window = 200000
	id := e.create()
	if u := e.open(id).Context; u.Used != 0 || u.Window != 200000 || u.Threshold != 140000 {
		t.Errorf("до ответа: %+v", u)
	} else if _, ok := u.Percent(); ok {
		t.Error("доля известна до ответа")
	}
	e.send(id, "раз")
	e.ended(id, 1)
	// 83993 + 2 создано + 5 из кэша + 7 выход = 84007.
	want := chat.ContextUse{Used: 84007, Window: 200000, Threshold: 140000}
	if u := e.open(id).Context; u != want {
		t.Errorf("после ответа: %+v", u)
	}
	ev := e.wait(id, 1, "заполнение", func(ev chat.Event) bool { return ev.Kind == chat.EventContext })
	if *ev.Context != want {
		t.Errorf("событие: %+v", ev.Context)
	}
	if p, ok := (chat.ContextUse{Used: 85000, Window: 200000}).Percent(); p != 42 || !ok {
		t.Errorf("доля: %d, %v", p, ok)
	}
	// У другой модели своего ответа ещё не было.
	e.must(e.svc.SetModel(ctx, id, "other"))
	if u := e.open(id).Context; u.Used != 0 {
		t.Errorf("после смены модели: %+v", u)
	}
	e.wait(id, 1, "заполнение новой модели", func(ev chat.Event) bool { return ev.Kind == chat.EventContext && ev.Context.Used == 0 })
	e.must(e.svc.SetModel(ctx, id, "local"))
	e.window = 0
	u := e.open(id).Context
	if _, ok := u.Percent(); ok || u.Used != 84007 || u.Window != 0 || u.Threshold != 0 {
		t.Errorf("окно неизвестно: %+v", u)
	}
}

func TestChatWindowFromServer(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(int, chtRequest) chtReply { return chtText("ок") })
	st.models = `{"data":[{"id":"a","meta":{"n_ctx":7}},{"id":"qwen-test","meta":{"n_ctx":4000}}]}`
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "раз")
	e.ended(id, 1)
	if u := e.open(id).Context; u.Window != 4000 || u.Threshold != 2800 {
		t.Errorf("окно сервера: %+v", u)
	}
	e.window = 1000 // профиль сильнее
	if u := e.open(id).Context; u.Window != 1000 {
		t.Errorf("окно профиля: %+v", u)
	}
}

// Сценарий «Автоматическое сжатие»: первой ступени хватает.
func TestChatAutoCompactCondenses(t *testing.T) {
	t.Parallel()
	long := "НАЧАЛО " + chtLong("шум")
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if n < 8 {
			reply := chtCalls(chtTerminal(fmt.Sprintf("t%d", n), "cat long.txt"))
			if n == 7 {
				reply.input = 900
			}
			return reply
		}
		return chtText("готово")
	})
	e := chtNew(t, st, nil)
	e.window = 1000
	e.write("long.txt", long)
	id := e.create()
	e.send(id, "найди причину")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 9 {
		t.Fatalf("запросов %d: сводка не нужна", len(reqs))
	}
	before, after := chtBody(reqs[7]), chtBody(reqs[8])
	if len(after) >= len(before) || !strings.Contains(after, "найди причину") {
		t.Errorf("запрос после сжатия: %d байт против %d", len(after), len(before))
	}
	chtPaired(t, reqs[8])
	state := e.open(id)
	if len(state.Messages) != 18 || len(state.Compactions) != 1 || state.Compactions[0].UpTo != state.Messages[16].ID {
		t.Errorf("диалог после сжатия: %d сообщений, сжатия %+v", len(state.Messages), state.Compactions)
	}
	if n := strings.Count(e.transcript(id), "НАЧАЛО"); n != 8 {
		t.Errorf("полных выводов в диалоге %d", n)
	}
	e.wait(id, 1, "отметка сжатия", func(ev chat.Event) bool {
		return ev.Kind == chat.EventCompaction && ev.Compaction.ID == state.Compactions[0].ID
	})
	e.wait(id, 1, "идёт сжатие", func(ev chat.Event) bool { return ev.Kind == chat.EventContext && ev.Context.Compacting })
	if state.Context.Compacting || state.Context.Used != 24 {
		t.Errorf("заполнение после сжатия: %+v", state.Context)
	}
	// Следующий ход идёт от сжатия, а не от полной истории.
	e.send(id, "спасибо")
	e.ended(id, 2)
	last := st.all()[9]
	chtPaired(t, last)
	if strings.Count(chtBody(last), "НАЧАЛО") >= 8 || !strings.Contains(last.last(), "спасибо") {
		t.Errorf("второй ход: %d байт", len(chtBody(last)))
	}
	if chtCompactions(e, id) != 1 {
		t.Error("лишнее сжатие")
	}
}

// Вторая ступень: первая почти ничего не дала, нужна сводка.
func TestChatAutoCompactSummarizes(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		switch {
		case chtIsSummary(r):
			return chtText("СВОДКА")
		case n < 7:
			reply := chtCalls(`{"type":"text","text":"`+chtLong("мысль")+`"}`, chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"*"}`))
			if n == 6 {
				reply.input = 900
			}
			return reply
		}
		return chtText("готово")
	})
	e := chtNew(t, st, nil)
	e.window = 1000
	id := e.create()
	e.send(id, "найди причину")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 9 || !chtIsSummary(reqs[7]) {
		t.Fatalf("запросов %d", len(reqs))
	}
	if len(reqs[7].Messages) != 1 || !strings.Contains(chtBody(reqs[7]), "мысль") || strings.Contains(chtBody(reqs[7]), `"tool_use"`) {
		t.Errorf("запрос сводки: %.300s", chtBody(reqs[7]))
	}
	first := fmt.Sprintf("%s", reqs[8].Messages[0].Content)
	chtContains(t, "первое сообщение", first, "СВОДКА", "найди причину")
	chtPaired(t, reqs[8])
	if len(chtBody(reqs[8])) >= len(chtBody(reqs[6])) || len(reqs[8].Messages) != 7 {
		t.Errorf("после сводки: %d сообщений", len(reqs[8].Messages))
	}
	// Сводка не показывается как ответ: ни сообщения, ни частей потока.
	if strings.Contains(e.transcript(id), "СВОДКА") {
		t.Error("сводка попала в диалог")
	}
	e.mu.Lock()
	for _, ev := range e.events {
		if ev.Kind == chat.EventDelta && strings.Contains(ev.Delta.Text, "СВО") {
			t.Error("сводка попала в поток ответа")
		}
	}
	e.mu.Unlock()
}

// Сценарий «Окно неизвестно, сервер отказал по длине» и повторное сжатие:
// задача пользователя переживает обе сводки.
func TestChatCompactOnRefusal(t *testing.T) {
	t.Parallel()
	var refuse int
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		switch {
		case chtIsSummary(r):
			return chtText(fmt.Sprintf("СВОДКА-%d", n))
		case len(r.Messages) >= 17 && refuse < 2:
			refuse++
			return chtReply{status: http.StatusBadRequest, reason: "request (9 tokens) exceeds the context window (8 tokens)"}
		case n >= 24:
			return chtText("готово")
		}
		return chtCalls(chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"*"}`))
	})
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "найди причину")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход: %+v", got)
	}
	if chtCompactions(e, id) != 2 || refuse != 2 {
		t.Fatalf("сжатий %d, отказов %d", chtCompactions(e, id), refuse)
	}
	reqs := st.all()
	last := reqs[len(reqs)-1]
	chtPaired(t, last)
	first := fmt.Sprintf("%s", last.Messages[0].Content)
	if strings.Count(first, "СВОДКА") != 1 || strings.Count(first, "найди причину") != 1 {
		t.Errorf("первое сообщение: %s", first)
	}
}

// Сценарий «Сжать не удалось».
func TestChatCompactDoesNotHelp(t *testing.T) {
	t.Parallel()
	refused := 0
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText("СВОДКА")
		}
		if n < 8 {
			return chtCalls(chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"*"}`))
		}
		refused++
		return chtReply{status: http.StatusBadRequest, reason: "prompt is too long"}
	})
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "найди причину")
	got := e.ended(id, 1)
	if got.State != history.TurnFailed || !strings.Contains(got.Reason, "does not fit") || refused != 2 {
		t.Errorf("ход: %+v, отказов %d", got, refused)
	}
	// Короткий диалог сжимать некуда.
	short := e.create()
	refused = 0
	e.send(short, "раз")
	if got := e.ended(short, 1); got.State != history.TurnFailed || !strings.Contains(got.Reason, "does not fit") || refused != 1 {
		t.Errorf("короткий диалог: %+v, отказов %d", got, refused)
	}
	if last := st.all()[len(st.all())-1]; chtIsSummary(last) {
		t.Error("запрошена сводка одного сообщения")
	}
	if chtCompactions(e, short) != 0 {
		t.Error("записано пустое сжатие")
	}
}

func TestChatManualCompact(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	hold := make(chan struct{})
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			reply := chtText("СВОДКА")
			reply.hold = hold
			return reply
		}
		return chtText(chtLong("ответ"))
	})
	e := chtNew(t, st, nil)
	id := e.create()
	if err := e.svc.Compact(ctx, id); !errors.Is(err, chat.ErrNothingToCompact) {
		t.Errorf("пустой диалог: %v", err)
	}
	for i := 1; i <= 5; i++ {
		e.send(id, fmt.Sprintf("вопрос %d", i))
		e.ended(id, i)
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.Compact(ctx, id) }()
	e.wait(id, 1, "идёт сжатие", func(ev chat.Event) bool { return ev.Kind == chat.EventContext && ev.Context.Compacting })
	if !e.open(id).Context.Compacting {
		t.Error("снимок не говорит о сжатии")
	}
	if err := e.svc.Compact(ctx, id); !errors.Is(err, history.ErrTurnRunning) {
		t.Errorf("второе сжатие: %v", err)
	}
	e.send(id, "вопрос 6")
	if state := e.open(id); len(state.Queue) != 1 || len(state.Turns) != 5 {
		t.Errorf("сообщение во время сжатия: %+v", state.Queue)
	}
	close(hold)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	e.ended(id, 6)
	reqs := st.all()
	last := reqs[len(reqs)-1]
	chtPaired(t, last)
	body := chtBody(last)
	chtContains(t, "запрос после сжатия", body, "СВОДКА", "вопрос 5", "вопрос 6")
	if strings.Contains(body, "вопрос 1") || strings.Contains(body, "вопрос 3") || strings.Count(body, "вопрос 5") != 1 || len(e.open(id).Messages) != 12 {
		t.Errorf("запрос после сжатия: %.300s", body)
	}
	// После сжатия прежний учёт модели недействителен.
	e.must(e.svc.Compact(ctx, id))
	if u := e.open(id).Context; u.Used != 0 || u.Compacting {
		t.Errorf("заполнение после сжатия: %+v", u)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var shown *chat.ContextUse
	for _, ev := range e.events {
		if ev.Kind == chat.EventContext {
			shown = ev.Context
		}
	}
	if shown.Compacting {
		t.Error("последнее событие говорит, что сжатие идёт")
	}
}

func TestChatCompactStopped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		reply := chtText("ответ")
		if chtIsSummary(r) {
			reply.hold = make(chan struct{})
		}
		return reply
	})
	e := chtNew(t, st, nil)
	id := e.create()
	for i := 1; i <= 5; i++ {
		e.send(id, "вопрос")
		e.ended(id, i)
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.Compact(ctx, id) }()
	e.wait(id, 1, "идёт сжатие", func(ev chat.Event) bool { return ev.Kind == chat.EventContext && ev.Context.Compacting })
	e.send(id, "в очереди")
	e.must(e.svc.Stop(ctx, id))
	select {
	case err := <-done:
		if err == nil {
			t.Error("остановленное сжатие удалось")
		}
	case <-time.After(chtWait):
		t.Fatal("сжатие не остановилось")
	}
	time.Sleep(100 * time.Millisecond)
	state := e.open(id)
	if len(state.Compactions) != 0 || len(state.Queue) != 1 || state.Context.Compacting {
		t.Errorf("после остановки: %+v", state)
	}
	// Вызов модели был: остановленное сжатие — в счёте вместе с пятью ходами.
	if calls := state.Usage.Paid.Calls + state.Usage.Free.Calls; calls != 6 {
		t.Errorf("вызовов после остановленного сжатия %d, нужно 6: %+v", calls, state.Usage)
	}
}

// Сводка длиннее истории: сжатия нет, но вызов и его токены — в счёте, а следующий
// ход видит историю целиком.
func TestChatCompactInVain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if chtIsSummary(r) {
			return chtText(strings.Repeat("длинная сводка ", 2000))
		}
		return chtText("ответ")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	for i := 1; i <= 5; i++ {
		e.send(id, fmt.Sprintf("вопрос %d", i))
		e.ended(id, i)
	}
	before := e.open(id).Usage
	if err := e.svc.Compact(ctx, id); !errors.Is(err, chat.ErrNothingToCompact) {
		t.Fatalf("сжатие без выигрыша: %v", err)
	}
	state := e.open(id)
	calls := func(u chat.Usage) int { return u.Paid.Calls + u.Free.Calls }
	tokens := func(u chat.Usage) int { return u.Paid.InputTokens + u.Free.InputTokens }
	if calls(state.Usage) != calls(before)+1 || tokens(state.Usage) <= tokens(before) {
		t.Errorf("расход: было %+v, стало %+v", before, state.Usage)
	}
	if len(state.Compactions) != 0 {
		t.Errorf("несостоявшееся сжатие в снимке: %+v", state.Compactions)
	}
	e.send(id, "вопрос 6")
	e.ended(id, 6)
	reqs := st.all()
	chtContains(t, "запрос после неудачного сжатия", chtBody(reqs[len(reqs)-1]), "вопрос 1", "вопрос 5", "вопрос 6")
}

// Хвост не начинается с результата: его вызов ушёл в сводку.
func TestChatCompactKeepsPairs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	empty := false
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		switch {
		case chtIsSummary(r) && empty:
			return chtText(" ")
		case chtIsSummary(r):
			return chtText("СВОДКА")
		case n < 4:
			return chtCalls(chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"`+strings.Repeat("a", 500)+`"}`))
		}
		return chtText("готово")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "найди причину")
	e.ended(id, 1)
	st.mu.Lock()
	empty = true
	st.mu.Unlock()
	if err := e.svc.Compact(ctx, id); err == nil || errors.Is(err, chat.ErrNothingToCompact) {
		t.Errorf("пустая сводка: %v", err)
	}
	if chtCompactions(e, id) != 0 {
		t.Error("записана пустая сводка")
	}
	st.mu.Lock()
	empty = false
	st.mu.Unlock()
	e.must(e.svc.Compact(ctx, id))
	e.send(id, "дальше")
	e.ended(id, 2)
	reqs := st.all()
	last := reqs[len(reqs)-1]
	chtPaired(t, last)
	chtContains(t, "запрос", chtBody(last), "СВОДКА", "найди причину", "дальше")
}

// Сообщения, ждавшие до сжатия, сжатие не отправляет: их отпускает только новый Send.
func TestChatCompactKeepsWaitingQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, stopped := range []bool{true, false} {
		for _, sendMore := range []bool{false, true} {
			t.Run(fmt.Sprintf("остановлен %v, новое сообщение %v", stopped, sendMore), func(t *testing.T) {
				turn, summary := make(chan struct{}), make(chan struct{})
				var mu sync.Mutex
				last := false
				st := chtNewStand(t, func(_ int, r chtRequest) chtReply {
					if chtIsSummary(r) {
						reply := chtText("СВОДКА")
						reply.hold = summary
						return reply
					}
					mu.Lock()
					defer mu.Unlock()
					if last {
						last = false
						reply := chtText("обрыв")
						reply.hold, reply.broken = turn, true
						return reply
					}
					return chtText(chtLong("ответ"))
				})
				e := chtNew(t, st, nil)
				id := e.create()
				for i := 1; i <= 5; i++ {
					e.send(id, fmt.Sprintf("вопрос %d", i))
					e.ended(id, i)
				}
				mu.Lock()
				last = true
				mu.Unlock()
				e.send(id, "вопрос 6")
				e.wait(id, 1, "часть ответа", func(ev chat.Event) bool { return ev.Kind == chat.EventDelta && ev.Delta.Text == "об" })
				e.send(id, "ждёт")
				if stopped {
					e.must(e.svc.Stop(ctx, id))
				} else {
					close(turn)
				}
				if got := e.ended(id, 6).State; stopped != (got == history.TurnStopped) || !stopped && got != history.TurnFailed {
					t.Fatalf("ход 6: %s", got)
				}
				done := make(chan error, 1)
				go func() { done <- e.svc.Compact(ctx, id) }()
				e.wait(id, 1, "идёт сжатие", func(ev chat.Event) bool { return ev.Kind == chat.EventContext && ev.Context.Compacting })
				if sendMore {
					e.send(id, "новое")
				}
				close(summary)
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if sendMore {
					e.ended(id, 7)
					reqs := st.all()
					chtContains(t, "запрос", chtBody(reqs[len(reqs)-1]), "ждёт", "новое")
					return
				}
				if s := e.open(id); len(s.Turns) != 6 || len(s.Queue) != 1 {
					t.Errorf("после сжатия: ходов %d, очередь %+v", len(s.Turns), s.Queue)
				}
				// Сжимать нечего — очередь всё равно ждёт.
				_ = e.svc.Compact(ctx, id)
				if s := e.open(id); len(s.Turns) != 6 || len(s.Queue) != 1 {
					t.Errorf("после второго сжатия: ходов %d, очередь %+v", len(s.Turns), s.Queue)
				}
			})
		}
	}
}
