package native

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

// Края потокового клиента, найденные при приёмке задачи 1.1 (add-gui, design §4.1).

// Сервер вправе прислать пустой первый кусок входа: это вызов без аргументов, а не битый JSON.
func TestStreamEmptyInputDelta(t *testing.T) {
	tool := `{"type":"tool_use","id":"t1","name":"glob","input":{}}`
	s, url := stcNew(t, stcSSE(stcStart(`{"input_tokens":1}`)+stcBlock(0, tool, stcJSONDelta(""))+stcEnd("tool_use", `{"output_tokens":1}`)))
	rep, err := stcClient(1).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	in, ok := stcBlocks(t, rep.Content)[0]["input"].(map[string]any)
	if !ok || len(in) != 0 || s.count() != 1 {
		t.Errorf("input = %v, запросов %d", in, s.count())
	}
}

// Ответ закончен на message_stop, даже если сервер держит соединение открытым.
func TestStreamReturnsAtMessageStop(t *testing.T) {
	_, url := stcNew(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, stcHello("done"))
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rep, err := stcClient(0).Send(ctx, stcReq(url), nil)
	if err != nil || rep.StopReason != "end_turn" {
		t.Errorf("ответ = %+v, ошибка = %v", rep, err)
	}
}

// Испорченный поток — обрыв с повтором: без паники и без молчаливой потери текста.
func TestStreamCorrupted(t *testing.T) {
	bad := map[string]string{
		"не JSON": stcStart(`{"input_tokens":1}`) + "data: {\"type\":\"content_bl\n\n" + stcEnd("end_turn", `{"output_tokens":1}`),
		"кусок неизвестного блока": stcStart(`{"input_tokens":1}`) + stcEvent("content_block_delta", `{"type":"content_block_delta","index":-1,"delta":`+stcTextDelta("x")+`}`) + stcEnd("end_turn", `{"output_tokens":1}`),
	}
	for name, body := range bad {
		s, url := stcNew(t, stcSSE(body), stcSSE(stcHello("ok")))
		rep, err := stcClient(1).Send(context.Background(), stcReq(url), nil)
		if err != nil || s.count() != 2 {
			t.Errorf("%s: ошибка = %v, запросов %d, нужно 2", name, err, s.count())
			continue
		}
		if b := stcBlocks(t, rep.Content); b[0]["text"] != "ok" {
			t.Errorf("%s: content = %s", name, rep.Content)
		}
	}
}

func TestStreamOddBlockIndex(t *testing.T) {
	_, url := stcNew(t, stcSSE(stcStart(`{"input_tokens":1}`)+
		stcBlock(-1, `{"type":"text","text":""}`, stcTextDelta("a"))+
		stcBlock(1<<40, `{"type":"text","text":""}`, stcTextDelta("b"))+
		stcEnd("end_turn", `{"output_tokens":1}`)))
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := stcBlocks(t, rep.Content); len(b) != 2 || b[0]["text"] != "a" || b[1]["text"] != "b" {
		t.Errorf("content = %s", rep.Content)
	}
}

// Блок незнакомого вида модель должна получить обратно нетронутым.
func TestStreamUnknownBlockKept(t *testing.T) {
	_, url := stcNew(t, stcSSE(stcStart(`{"input_tokens":1}`)+
		stcBlock(0, `{"type":"redacted_thinking","data":"zz"}`)+stcEnd("end_turn", `{"output_tokens":1}`)))
	rep, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if b := stcBlocks(t, rep.Content); len(b) != 1 || b[0]["type"] != "redacted_thinking" || b[0]["data"] != "zz" {
		t.Errorf("content = %s", rep.Content)
	}
}

// Без инструментов и системной инструкции полей в запросе нет: null вместо списка — отказ 400.
func TestStreamOmitsEmptyFields(t *testing.T) {
	s, url := stcNew(t, stcSSE(stcHello("ok")))
	req := stcReq(url)
	req.System = ""
	if _, err := stcClient(0).Send(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"tools", "system"} {
		if v, ok := s.bodies[0][f]; ok {
			t.Errorf("%s = %v, поля быть не должно", f, v)
		}
	}
}

func TestStreamPlainRefusalText(t *testing.T) {
	_, url := stcNew(t, stcStatus(404, "no such route"))
	_, err := stcClient(0).Send(context.Background(), stcReq(url), nil)
	var me *ModelError
	if !errors.As(err, &me) || me.Status != 404 || me.Message != "no such route" {
		t.Errorf("ошибка = %v", err)
	}
}
