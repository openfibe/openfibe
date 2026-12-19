package native

// Правки по ревью complete-token-accounting: известная часть расхода
// неудачного запроса входит и в итог исполнителя, а не только в журнал.

import (
	"context"
	"testing"
)

func TestTPFailedRequestUsageInResult(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{status: 400, body: `{"error":{"type":"invalid_request_error","message":"bad"},"usage":{"input_tokens":4,"output_tokens":1}}`})
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatal("отказ модели обязан дать итог с IsError")
	}
	p := l.Project()
	if res.InputTokens != p.TotalInputTokens || res.OutputTokens != p.OutputTokens {
		t.Errorf("итог исполнителя %d/%d расходится с журналом %d/%d", res.InputTokens, res.OutputTokens, p.TotalInputTokens, p.OutputTokens)
	}
}

// Успешный повтор: расход неудачной отправки входит в итог исполнителя (запрос к стенду).
func TestTPRetrySuccessKeepsFailedUsage(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{status: 500, body: `{"usage":{"input_tokens":4},"error":{"message":"retry"}}`}, fakeOK(fakeMessage("end_turn", `{"input_tokens":6,"output_tokens":2}`, fakeText("ok"))))
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := l.Project()
	if res.InputTokens != 10 || res.OutputTokens != 2 || res.InputTokens != p.TotalInputTokens {
		t.Fatalf("итог %d/%d, журнал %d/%d", res.InputTokens, res.OutputTokens, p.TotalInputTokens, p.OutputTokens)
	}
}

// Потоковый клиент: расход неудачных отправок возвращается в Retried.
func TestStreamRetriedUsage(t *testing.T) {
	_, url := stcNew(t, stcStatus(500, `{"usage":{"input_tokens":4,"output_tokens":1},"error":{"message":"retry"}}`), stcSSE(stcHello("ok")))
	rep, err := stcClient(1).Send(context.Background(), stcReq(url), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := (StreamUsage{InputTokens: 4, OutputTokens: 1}); rep.Retried != want {
		t.Fatalf("Retried = %+v, нужно %+v", rep.Retried, want)
	}
	if want := (StreamUsage{InputTokens: 1, OutputTokens: 2}); rep.Usage != want {
		t.Fatalf("Usage = %+v, нужно %+v", rep.Usage, want)
	}
}
