package native

// Новые тесты изменения complete-token-accounting (tasks 1.2): сбор usage до
// разбора содержимого и сохранение доступных частей при ошибках, обрыве и
// отмене; каждая фактическая отправка получает свою попытку. Существующие
// *_test.go не меняются.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// tpInt — значение поля usage: явный ноль выражается &0, отсутствие — nil.
func tpInt(v int) *int { return &v }

// tpRun запускает исполнителя с приёмником наблюдений и возвращает проекцию.
func tpRun(t *testing.T, srv *httptest.Server, mutate func(*executor.ExecRequest)) (*executor.AttemptLedger, executor.ExecResult, error) {
	t.Helper()
	l := executor.NewAttemptLedger()
	req := testRequest(t, srv)
	req.UsageSink = l
	req.UsageOwner = "candidate-1"
	req.UsageRole = "candidate"
	if mutate != nil {
		mutate(&req)
	}
	e := New(Options{RetryDelays: []time.Duration{time.Millisecond}})
	res, err := e.Run(context.Background(), req)
	return l, res, err
}

func TestTPUsageBeforeContentParse(t *testing.T) {
	// Неверный Content при usage 12 входных и 3 выходных: итог попытки сохраняет
	// 12 и 3, пробел помечен причиной разбора.
	_, srv := newFakeModel(t, fakeOK(`{"id":"m","type":"message","role":"assistant","model":"m","content":"сломалось","stop_reason":"end_turn","usage":{"input_tokens":12,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":3}}`))
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatal("невалидный Content обязан дать итог с IsError")
	}
	if res.InputTokens != 12 || res.OutputTokens != 3 {
		t.Errorf("разбор потерял usage: вход %d, выход %d, нужно 12 и 3", res.InputTokens, res.OutputTokens)
	}
	p := l.Project()
	if p.Calls != 1 || p.TotalInputTokens != 12 || p.OutputTokens != 3 {
		t.Errorf("проекция: %+v", p)
	}
	if p.Gaps[executor.GapContentUnparsable] != 1 {
		t.Errorf("причина разбора не сохранена: %v", p.Gaps)
	}
	if p.Completeness != executor.CompletenessPartial {
		t.Errorf("статус %q, нужен partial", p.Completeness)
	}
}

func TestTPAPIErrorThenSuccessfulRetry(t *testing.T) {
	// Ошибка API и успешный повтор: каждая отправка — своя попытка; usage
	// первой (без выхода) и второй сохранены раздельно.
	_, srv := newFakeModel(t,
		fakeReply{status: 500, body: `{"error":{"type":"api_error","message":"boom"}}`},
		fakeOK(fakeMessage("end_turn", `{"input_tokens":6,"output_tokens":2}`, fakeText("готово"))),
	)
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if res.IsError {
		t.Fatalf("повтор не дал успеха: %q", res.ResultText)
	}
	if res.InputTokens != 6 || res.OutputTokens != 2 {
		t.Errorf("итог %d/%d, нужно 6/2", res.InputTokens, res.OutputTokens)
	}
	p := l.Project()
	if p.Calls != 2 {
		t.Errorf("обращений %d, нужно 2 (отказ и повтор — раздельные попытки)", p.Calls)
	}
	if p.TotalInputTokens != 6 || p.OutputTokens != 2 {
		t.Errorf("usage повтора потерян: %+v", p)
	}
	if p.CallsWithoutUsage != 1 {
		t.Errorf("отказ без usage: %d, нужно 1", p.CallsWithoutUsage)
	}
	if p.Gaps[executor.GapAPIError] != 1 {
		t.Errorf("причина ошибки API не сохранена: %v", p.Gaps)
	}
	if p.Completeness != executor.CompletenessPartial {
		t.Errorf("статус %q, нужен partial", p.Completeness)
	}
}

func TestTPAPIErrorExhaustedIsGap(t *testing.T) {
	// Ошибки API без успеха: каждая отправка — обращение без usage, пробел —
	// причиной ошибки API.
	_, srv := newFakeModel(t, fakeReply{status: 500, body: `{"error":{"type":"api_error","message":"boom"}}`})
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !res.IsError {
		t.Fatal("отказ модели обязан дать итог с IsError")
	}
	p := l.Project()
	if p.Calls != 2 || p.CallsWithoutUsage != 2 {
		t.Errorf("проекция: %+v", p)
	}
	if p.Gaps[executor.GapAPIError] != 2 {
		t.Errorf("причина ошибки API не сохранена: %v", p.Gaps)
	}
	if p.Completeness != executor.CompletenessUnknown {
		t.Errorf("статус %q, нужен unknown", p.Completeness)
	}
}

func TestTPCancelDuringSendIsGap(t *testing.T) {
	// Отмена отправленного запроса: обращение есть, usage нет, пробел — отмена.
	_, srv := newFakeModel(t, fakeReply{hang: true})
	l2 := executor.NewAttemptLedger()
	req := testRequest(t, srv)
	req.UsageSink = l2
	ctx, cancel := context.WithCancel(context.Background())
	e := New(Options{RetryDelays: nil})
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, _ = e.Run(ctx, req)
	p := l2.Project()
	if p.Gaps[executor.GapCancelled] != 1 {
		t.Errorf("отмена не помечена пропуском: %v", p.Gaps)
	}
	if p.CallsWithoutUsage != 1 {
		t.Errorf("отправленный вызов без usage: %d, нужно 1", p.CallsWithoutUsage)
	}
	if p.Completeness != executor.CompletenessUnknown {
		t.Errorf("статус %q, нужен unknown", p.Completeness)
	}
}

func TestTPCancelBeforeSendHasNoCall(t *testing.T) {
	// Отмена до отправки не создаёт обращения.
	_, srv := newFakeModel(t, fakeReply{hang: true})
	l := executor.NewAttemptLedger()
	req := testRequest(t, srv)
	req.UsageSink = l
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // отмена до первого запроса
	e := New(Options{RetryDelays: nil})
	_, _ = e.Run(ctx, req)
	p := l.Project()
	if p.Calls != 0 {
		t.Errorf("отмена до отправки создала обращение: %+v", p)
	}
	if p.UncertainSends != 0 {
		t.Errorf("отмена до отправки помечена неопределённой: %+v", p)
	}
}

func TestTPStreamBrokenKeepsLastSnapshot(t *testing.T) {
	// Обрыв потока openai-формата после снимков выхода 2 и 5: доступный
	// итог — 5, ошибка возвращается вместе с частями.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"раз\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":2,\"prompt_tokens_details\":{\"cached_tokens\":0}}}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":5,\"prompt_tokens_details\":{\"cached_tokens\":0}}}\n\n")
		// обрыв: соединение закрывается без [DONE] и finish_reason
	}))
	t.Cleanup(srv.Close)
	c := NewStreamClient(StreamOptions{RetryDelays: []time.Duration{time.Millisecond}})
	l := executor.NewAttemptLedger()
	req := StreamRequest{OnAttempt: TrackUsage(l, "x", "y", "m", executor.BandFree), BaseURL: srv.URL, Model: "m", Format: formatOpenAI, APIKey: "k", Session: "s"}
	reply, err := c.Send(context.Background(), req, nil)
	if err == nil {
		t.Fatal("обрыв обязан вернуть ошибку")
	}
	if p := l.Project(); p.Calls != 2 || p.OutputTokens != 10 || p.Gaps[executor.GapStreamBroken] != 2 {
		t.Fatal(p)
	}
	if reply.Usage.OutputTokens != 5 {
		t.Errorf("снимки 2 и 5 с обрывом: output=%d, нужно 5", reply.Usage.OutputTokens)
	}
	if reply.Usage.InputTokens != 7 {
		t.Errorf("вход потерян при обрыве: %+v", reply.Usage)
	}
}

func TestTPSuccessObservesSnapshot(t *testing.T) {
	// Успех: usage одной попытки — снимок, проекция complete; общий вход
	// включает кэш (60 обычных + 30 чтение + 10 запись = 100).
	_, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn",
		`{"input_tokens":60,"cache_read_input_tokens":30,"cache_creation_input_tokens":10,"output_tokens":5}`,
		fakeText("готово"))))
	l, res, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	if !strings.Contains(res.ResultText, "готово") && res.ResultText != "готово" {
		t.Errorf("итог: %q", res.ResultText)
	}
	p := l.Project()
	if p.TotalInputTokens != 100 || p.OrdinaryInputTokens != 60 {
		t.Errorf("вход: общий %d, обычный %d, нужно 100 и 60", p.TotalInputTokens, p.OrdinaryInputTokens)
	}
	if p.CacheReadInputTokens != 30 || p.CacheCreationInputTokens != 10 || p.OutputTokens != 5 {
		t.Errorf("кэш и выход: %+v", p)
	}
	if p.Completeness != executor.CompletenessComplete {
		t.Errorf("статус %q, нужен complete", p.Completeness)
	}
	if !p.CountersExact {
		t.Error("счётчики прямого транспорта обязаны быть точными")
	}
}

func TestTPExplicitZeroUsageIsComplete(t *testing.T) {
	// Явный ноль расхода сохраняется как ноль: complete, не пропуск.
	_, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn",
		`{"input_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":0}`,
		fakeText("готово"))))
	l, _, err := tpRun(t, srv, nil)
	if err != nil {
		t.Fatalf("ошибка Run: %v", err)
	}
	p := l.Project()
	if p.Calls != 1 || p.CallsWithoutUsage != 0 {
		t.Errorf("явный ноль потерял наблюдение: %+v", p)
	}
	if p.Completeness != executor.CompletenessComplete {
		t.Errorf("статус %q, нужен complete", p.Completeness)
	}
	_ = tpInt
}

func TestTPStreamTimeoutIsGap(t *testing.T) {
	// Истёкший срок запроса: обращение без usage, пробел — срок или отмена.
	_, srv := newFakeModel(t, fakeReply{hang: true})
	l := executor.NewAttemptLedger()
	req := testRequest(t, srv)
	req.UsageSink = l
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	e := New(Options{RetryDelays: nil})
	_, _ = e.Run(ctx, req)
	p := l.Project()
	if p.Gaps[executor.GapTimedOut] != 1 && p.Gaps[executor.GapCancelled] != 1 {
		t.Errorf("срок не помечен пропуском: %v", p.Gaps)
	}
	if p.CallsWithoutUsage != 1 {
		t.Errorf("вызов без usage: %+v", p)
	}
}

func TestUsageErrorWithRetry(t *testing.T) {
	_, srv := newFakeModel(t, fakeReply{status: 500, body: `{"usage":{"input_tokens":4},"error":{"message":"retry"}}`}, fakeOK(fakeMessage("end_turn", `{"input_tokens":6,"output_tokens":2}`, fakeText("ok"))))
	l, _, err := tpRun(t, srv, nil)
	if p := l.Project(); err != nil || p.TotalInputTokens != 10 || p.OutputTokens != 2 || p.CallsWithoutUsage != 0 || p.Partial[executor.GapAPIError] != 1 {
		t.Fatal(p, err)
	}
}
