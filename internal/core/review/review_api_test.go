package review

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/native"
)

type rvKey string

func (k rvKey) Get(context.Context, string) (string, bool, error) { return string(k), true, nil }

// Сценарий «Ответ не по схеме» с настоящим исполнителем: сервис отвечает текстом
// и после напоминания. Вызов оплачен, текст остаётся, ключ из него вырезан.
func TestReviewAPITextAnswerIsKept(t *testing.T) {
	const key = "sk-review-secret"
	for text, want := range map[string]Review{
		"looks risky, " + key: {Verdict: VerdictUnstructured, Summary: "looks risky, [redacted]"},
		`{"verdict":"concerns","summary":"check","findings":[{"severity":"high","text":"overflow"}]}`: {Verdict: VerdictConcerns, Summary: "check", Findings: []Finding{{Severity: "high", Text: "overflow"}}},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			raw, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]any{"content": text}, "finish_reason": "stop"}}})
			_, _ = io.WriteString(w, fmt.Sprintf("data: %s\n\ndata: [DONE]\n\n", raw))
		}))
		repo, base := rvInitRepo(t, false)
		p := rvProfile("glm", config.KindAPI, "glm", config.LanePaid)
		p.BaseURL, p.Model, p.Format = srv.URL, "m", config.FormatOpenAI
		r := Run(context.Background(), repo, native.New(native.Options{Keys: rvKey(key)}), nil, rvOpts(base, p))[0]
		srv.Close()
		if r.State != StateDone || r.Verdict != want.Verdict || r.Summary != want.Summary || len(r.Findings) != len(want.Findings) {
			t.Errorf("ответ %q: %+v", text, r)
		}
		if data, _ := json.Marshal(r); strings.Contains(string(data), key) {
			t.Errorf("ключ в записи: %s", data)
		}
	}
}
