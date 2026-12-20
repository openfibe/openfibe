package chat_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// sigRefusal — отказ сервера Anthropic: блок рассуждений привязан к другому
// префиксу (системный промпт с AGENTS.md изменился после git pull).
const sigRefusal = "messages.1.content.0: Invalid `signature` in `thinking` block. " +
	"The block is bound to a different conversation. Remove the block, or set the `signature` field " +
	"to a value that matches the current conversation. The `system` prompt differs from the one this block was created with."

const (
	sigOld1 = "sig-old-1"   // подпись thinking ответа первого хода
	sigOld2 = "red-old-2"   // данные redacted_thinking ответа второго хода
	sigNew  = "новая мысль" // рассуждение ответа на «hi» — записано уже под новым префиксом
)

// sigAll — всё содержимое запроса одной строкой.
func sigAll(r chtRequest) string {
	var b strings.Builder
	for _, m := range r.Messages {
		for _, c := range m.Content {
			b.WriteString(string(c))
		}
	}
	return b.String()
}

// sigHasOld — в запросе есть рассуждения сообщений, записанных до смены префикса.
func sigHasOld(r chtRequest) bool {
	s := sigAll(r)
	return strings.Contains(s, sigOld1) || strings.Contains(s, sigOld2)
}

// sigThinkingNew — в запросе есть рассуждение свежего ответа (после границы).
func sigThinkingNew(r chtRequest) bool { return strings.Contains(sigAll(r), sigNew) }

// sigNoEmpty — в запросе нет сообщений с пустым содержимым.
func sigNoEmpty(t *testing.T, what string, r chtRequest) {
	t.Helper()
	for i, m := range r.Messages {
		if len(m.Content) == 0 {
			t.Errorf("%s: сообщение %d с пустым содержимым: %+v", what, i, m)
		}
	}
}

// sigSeed строит в диалоге два законченных хода: вопрос пользователя и ответ
// ассистента той же модели с рассуждениями прежнего префикса — подписанным
// thinking в первом и redacted_thinking во втором.
func sigSeed(t *testing.T, e *chtEnv, id string) {
	t.Helper()
	ctx := context.Background()
	turns := []struct {
		user  string
		reply json.RawMessage
	}{
		{"раз", json.RawMessage(`[{"type":"thinking","thinking":"старая мысль","signature":"` + sigOld1 + `"},{"type":"text","text":"первый ответ"}]`)},
		{"два", json.RawMessage(`[{"type":"redacted_thinking","data":"` + sigOld2 + `"},{"type":"text","text":"второй ответ"}]`)},
	}
	for _, tn := range turns {
		tr, err := e.store.StartTurn(ctx, id, "local", false)
		e.must(err)
		for _, m := range []history.Message{
			{SessionID: id, Turn: tr.Number, Role: "user", Content: json.RawMessage(`[{"type":"text","text":"` + tn.user + `"}]`)},
			{SessionID: id, Turn: tr.Number, Role: "assistant", Content: tn.reply, Model: "local"},
		} {
			if _, err := e.store.AppendMessage(ctx, m); err != nil {
				e.t.Fatalf("посев сообщения: %v", err)
			}
		}
		e.must(e.store.FinishTurn(ctx, id, tr.Number, history.TurnDone, ""))
	}
}

// Сценарий «Восстановление после отказа о подписи»: два прежних ответа несут
// рассуждения старого префикса, сервер отказывает любым запросом с ними. Ход
// «hi» повторяется один раз без рассуждений и заканчивается успехом; ход
// «again» уходит одним запросом: старые рассуждения убраны, свежие — на месте.
func TestThinkingSignatureRecovery(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if sigHasOld(r) && strings.Contains(r.last(), "hi") {
			return chtReply{status: http.StatusBadRequest, reason: sigRefusal}
		}
		if n == 1 { // повтор «hi»: ответ со свежим рассуждением
			return chtReply{blocks: []string{`{"type":"thinking","thinking":"` + sigNew + `"}`, `{"type":"text","text":"привет"}`}}
		}
		return chtText("снова")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "hi")
	if got := e.ended(id, 3); got.State != history.TurnDone {
		t.Fatalf("ход «hi»: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 2 {
		t.Fatalf("на восстановление «hi» ушло запросов %d, нужно 2", len(reqs))
	}
	if !sigHasOld(reqs[0]) {
		t.Errorf("первый запрос «hi» не нёс рассуждений прежних ответов: %s", sigAll(reqs[0]))
	}
	if sigHasOld(reqs[1]) {
		t.Errorf("повтор «hi» отправил рассуждения прежних ответов: %s", sigAll(reqs[1]))
	}
	if reqs[0].System != reqs[1].System {
		t.Error("повтор изменил системный промпт запроса")
	}
	chtContains(t, "повтор «hi»", sigAll(reqs[1]), "раз", "два", "hi")
	sigNoEmpty(t, "первый запрос «hi»", reqs[0])
	sigNoEmpty(t, "повтор «hi»", reqs[1])
	e.send(id, "again")
	if got := e.ended(id, 4); got.State != history.TurnDone {
		t.Fatalf("ход «again»: %+v", got)
	}
	reqs = st.all()
	if len(reqs) != 3 {
		t.Fatalf("ход «again» ушёл %d запросами, нужно один поверх прежних двух", len(reqs)-2)
	}
	if sigHasOld(reqs[2]) {
		t.Errorf("ход «again» отправил рассуждения до границы: %s", sigAll(reqs[2]))
	}
	if !sigThinkingNew(reqs[2]) {
		t.Errorf("ход «again» потерял рассуждение свежего ответа: %s", sigAll(reqs[2]))
	}
	// Ничего в хранилище не изменилось: рассуждения прежних ответов на месте.
	var stored string
	for _, m := range e.open(id).Messages {
		stored += string(m.Content)
	}
	chtContains(t, "история", stored, sigOld1, sigOld2, "старая мысль")
}

// Сценарий «Фильтрация дальше по восстановленному ходу»: повторный запрос хода
// с вызовом инструмента получает результат и уходит снова — без рассуждений
// до границы и со свежими.
func TestThinkingSignatureFilteredWithinTurn(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if sigHasOld(r) {
			return chtReply{status: http.StatusBadRequest, reason: sigRefusal}
		}
		if n == 1 { // повтор «hi»: свежее рассуждение и вызов инструмента
			return chtCalls(`{"type":"thinking","thinking":"`+sigNew+`"}`, chtCall("t1", "glob", `{"pattern":"*"}`))
		}
		return chtText("готово")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "hi")
	if got := e.ended(id, 3); got.State != history.TurnDone {
		t.Fatalf("ход «hi»: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 3 {
		t.Fatalf("запросов %d, нужно 3: отказ, повтор, запрос после результата", len(reqs))
	}
	if sigHasOld(reqs[1]) {
		t.Errorf("повтор «hi» отправил рассуждения до границы: %s", sigAll(reqs[1]))
	}
	if sigHasOld(reqs[2]) {
		t.Errorf("запрос после результата отправил рассуждения до границы: %s", sigAll(reqs[2]))
	}
	if !sigThinkingNew(reqs[2]) {
		t.Errorf("запрос после результата потерял свежие рассуждения: %s", sigAll(reqs[2]))
	}
	chtContains(t, "запрос после результата", sigAll(reqs[2]), `"tool_use_id":"t1"`)
	for _, r := range reqs {
		sigNoEmpty(t, "запрос", r)
	}
}

// Сценарий «Граница не выходит за диалог»: восстановление одного диалога не
// убирает рассуждения из запросов другого.
func TestThinkingSignatureDialogueIsolation(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		if sigHasOld(r) && strings.Contains(r.last(), "hi") {
			return chtReply{status: http.StatusBadRequest, reason: sigRefusal}
		}
		return chtText("ок")
	})
	e := chtNew(t, st, nil)
	first, second := e.create(), e.create()
	sigSeed(t, e, first)
	sigSeed(t, e, second)
	e.send(first, "hi")
	if got := e.ended(first, 3); got.State != history.TurnDone {
		t.Fatalf("ход «hi» первого диалога: %+v", got)
	}
	e.send(second, "заново")
	if got := e.ended(second, 3); got.State != history.TurnDone {
		t.Fatalf("ход второго диалога: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 3 {
		t.Fatalf("запросов %d, нужно 3", len(reqs))
	}
	if !sigHasOld(reqs[2]) {
		t.Errorf("второй диалог потерял рассуждения прежних ответов: %s", sigAll(reqs[2]))
	}
}

// Сценарий «Повторный отказ»: повторный запрос снова получает тот же отказ —
// ход кончается сбоем с текстом сервера, третьего запроса нет.
func TestThinkingSignatureRepeatedRefusal(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(int, chtRequest) chtReply {
		return chtReply{status: http.StatusBadRequest, reason: sigRefusal}
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "hi")
	if got := e.ended(id, 3); got.State != history.TurnFailed || !strings.Contains(got.Reason, "bound to a different conversation") {
		t.Fatalf("ход: %+v", got)
	}
	if n := len(st.all()); n != 2 {
		t.Fatalf("запросов %d: повтор должен быть ровно один", n)
	}
}

// Контрпример «Чужая ошибка 400»: другой отказ не повторяется — ход кончается
// сбоем сразу, сервер получил один запрос.
func TestThinkingSignatureUnrelated400(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(int, chtRequest) chtReply {
		return chtReply{status: http.StatusBadRequest, reason: "messages.0: invalid request"}
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "hi")
	if got := e.ended(id, 3); got.State != history.TurnFailed || !strings.Contains(got.Reason, "invalid request") {
		t.Fatalf("ход: %+v", got)
	}
	if n := len(st.all()); n != 1 {
		t.Fatalf("запросов %d: чужая ошибка 400 не повторяется", n)
	}
}

// Сценарий «Проверка статуса и точного текста»: отказ с тем же текстом при
// другом статусе и 400 со строчными буквами не повторяются.
func TestThinkingSignatureStatusAndText(t *testing.T) {
	t.Parallel()
	// n 0 — тот же отказ при статусе 500; n 1 — 400 со строчными буквами.
	st := chtNewStand(t, func(n int, _ chtRequest) chtReply {
		if n == 0 {
			return chtReply{status: http.StatusInternalServerError, reason: sigRefusal}
		}
		return chtReply{status: http.StatusBadRequest, reason: "invalid `signature` in `thinking` block"}
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "сервер ответил пятьсот")
	if got := e.ended(id, 3); got.State != history.TurnFailed || !strings.Contains(got.Reason, "500") {
		t.Fatalf("ход со статусом 500: %+v", got)
	}
	e.send(id, "сообщение со строчными буквами")
	if got := e.ended(id, 4); got.State != history.TurnFailed || !strings.Contains(got.Reason, "invalid `signature` in `thinking` block") {
		t.Fatalf("ход со строчным текстом: %+v", got)
	}
	if n := len(st.all()); n != 2 {
		t.Fatalf("запросов %d: ни один случай не повторяется", n)
	}
}

// Сценарий «Граница обновляется»: после восстановления префикс меняется снова,
// и следующий отказ сдвигает границу на новое место — последний ход уходит
// одним запросом без любых старых рассуждений.
func TestThinkingSignatureBoundaryAdvances(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, func(n int, r chtRequest) chtReply {
		s := sigAll(r)
		if strings.Contains(s, sigOld1) || strings.Contains(s, sigOld2) || strings.Contains(s, sigNew) {
			return chtReply{status: http.StatusBadRequest, reason: sigRefusal}
		}
		if n == 1 { // повтор «hi»: рассуждение, которое потом тоже станет старым
			return chtReply{blocks: []string{`{"type":"thinking","thinking":"` + sigNew + `"}`, `{"type":"text","text":"привет"}`}}
		}
		return chtText("ок")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	sigSeed(t, e, id)
	e.send(id, "hi")
	if got := e.ended(id, 3); got.State != history.TurnDone {
		t.Fatalf("ход «hi»: %+v", got)
	}
	e.send(id, "заново")
	if got := e.ended(id, 4); got.State != history.TurnDone {
		t.Fatalf("ход «заново»: %+v", got)
	}
	e.send(id, "и дальше")
	if got := e.ended(id, 5); got.State != history.TurnDone {
		t.Fatalf("ход «и дальше»: %+v", got)
	}
	reqs := st.all()
	if len(reqs) != 5 {
		t.Fatalf("запросов %d, нужно 5: два на «hi», два на «заново», один на «и дальше»", len(reqs))
	}
	if sigThinkingNew(reqs[4]) || sigHasOld(reqs[4]) {
		t.Errorf("граница не обновилась: последний ход нёс рассуждения: %s", sigAll(reqs[4]))
	}
}
