package native

// Правки по ревью complete-token-accounting: известная часть расхода
// неудачного запроса входит и в итог исполнителя, а не только в журнал.

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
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

// Повтор не раздувает вход последнего ответа: контекст и порог сжатия видят
// только успешный ответ, итог исполнителя — обе отправки; ключ модели — имя профиля.
func TestTPRetryKeepsContextOfLastReply(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{status: 500, body: `{"usage":{"input_tokens":40000},"error":{"message":"retry"}}`}, fakeOK(fakeMessage("end_turn", `{"input_tokens":40,"output_tokens":2}`, fakeText("ok"))))
	var used []int
	l, res, err := tpRun(t, srv, func(r *executor.ExecRequest) {
		r.OnProgress = func(p executor.AgentProgress) {
			if p.ContextUsed > 0 {
				used = append(used, p.ContextUsed)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.InputTokens != 40040 || res.OutputTokens != 2 {
		t.Fatalf("итог %d/%d, нужно 40040/2", res.InputTokens, res.OutputTokens)
	}
	if len(used) == 0 || slices.Max(used) != 42 {
		t.Fatalf("заполнение контекста %v, нужно 42", used)
	}
	if g := l.Groups(); len(g) != 1 || g[0].Model != "basalt" {
		t.Fatalf("ключ модели: %+v", g)
	}
}

// Срок истёк в паузе перед повтором: расход неудачной отправки в итоге один раз,
// как в журнале (стенд).
func TestTPDeadlineInRetryPauseCountedOnce(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{status: 500, body: `{"usage":{"input_tokens":100,"output_tokens":50},"error":{"message":"retry"}}`})
	l := executor.NewAttemptLedger()
	req := testRequest(t, srv)
	req.UsageSink, req.Timeout = l, 300*time.Millisecond
	res, err := New(Options{RetryDelays: []time.Duration{5 * time.Second}}).Run(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	p := l.Project()
	if p.TotalInputTokens != 100 || res.InputTokens != 100 || res.OutputTokens != 50 {
		t.Fatalf("итог %d/%d, журнал %d/%d", res.InputTokens, res.OutputTokens, p.TotalInputTokens, p.OutputTokens)
	}
}

// Отмена в паузе перед повтором (потоковый клиент): расход последней отправки
// только в Usage, Retried его не дублирует.
func TestStreamCancelInPauseNoDoubleUsage(t *testing.T) {
	_, url := stcNew(t, stcStatus(500, `{"usage":{"input_tokens":100,"output_tokens":50},"error":{"message":"retry"}}`))
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	rep, err := NewStreamClient(StreamOptions{RetryDelays: []time.Duration{5 * time.Second}}).Send(ctx, stcReq(url), nil)
	if err == nil {
		t.Fatal("отмена обязана дать ошибку")
	}
	if want := (StreamUsage{InputTokens: 100, OutputTokens: 50}); rep.Usage != want || rep.Retried != (StreamUsage{}) {
		t.Fatalf("Usage %+v, Retried %+v", rep.Usage, rep.Retried)
	}
}
