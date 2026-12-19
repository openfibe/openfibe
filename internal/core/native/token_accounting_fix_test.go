package native

// Правки по ревью complete-token-accounting: известная часть расхода
// неудачного запроса входит и в итог исполнителя, а не только в журнал.

import "testing"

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
