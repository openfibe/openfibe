package native_test

// Правки по ревью complete-token-accounting: расход неудачной отправки не
// раздувает вход последнего ответа ни на пути профиля api, ни в пороге сжатия;
// ответ 200 не той формы не теряет usage в итоге.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Профиль api: после 500 с usage контекст — только успешный ответ, итог — оба.
func TestAPIRetryKeepsContextOfLastReply(t *testing.T) {
	var rec advRecord
	srv := httptest.NewServer(rec.handler(t,
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(500)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":"retry"},"usage":{"input_tokens":40000}}`)
		},
		func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, advAnthroText("ok")) },
	))
	defer srv.Close()
	req := advAPIReq(t, advAPIProfile(srv, config.FormatAnthropic, config.LaneFree), executor.ModeReadOnly)
	var used []int
	req.OnProgress = func(p executor.AgentProgress) {
		if p.ContextUsed > 0 {
			used = append(used, p.ContextUsed)
		}
	}
	res, err := advAPIEx(advAPIStore(t, srv, "sk-retry")).Run(t.Context(), req)
	if err != nil || res.IsError {
		t.Fatalf("Run: %v %q", err, res.ResultText)
	}
	if rec.count() != 2 || res.InputTokens != 40005 {
		t.Fatalf("запросов %d, итог входа %d, нужно 2 и 40005", rec.count(), res.InputTokens)
	}
	if len(used) == 0 || slices.Max(used) >= 1000 {
		t.Fatalf("заполнение контекста %v включает неудачную отправку", used)
	}
}

// Стенд: неудачная отправка на 420 000 перед ответом со входом 1 не сжимает
// вывод инструментов — порог считается по последнему ответу.
func TestRetryDoesNotTriggerCondense(t *testing.T) {
	big := cdpReply("tool_use", cdpUsage(1), cdpUse("t1", "read_file", `{"path":"big.txt"}`))
	replies := []struct {
		status int
		body   string
	}{{200, big}, {200, cdpRead("t2", cdpUsage(1))}, {200, cdpRead("t3", cdpUsage(1))},
		{500, `{"error":{"message":"retry"},"usage":{"input_tokens":420000}}`}, {200, cdpRead("t4", cdpUsage(1))}, {200, cdpEnd()}}
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r := replies[min(n, len(replies)-1)]
		n++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(r.status)
		_, _ = io.WriteString(w, r.body)
	}))
	defer srv.Close()
	req := probeReq(t, srv)
	for name, body := range map[string]string{"big.txt": strings.Repeat("x", 5000), "small.txt": "s"} {
		if err := os.WriteFile(filepath.Join(req.WorkDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}}).Run(t.Context(), req)
	if err != nil || res.IsError {
		t.Fatalf("Run: %v %q", err, res.ResultText)
	}
	if res.InputTokens < 420000 {
		t.Fatalf("итог входа %d без неудачной отправки", res.InputTokens)
	}
	if c := cdpCount(t, res); c != 0 {
		t.Fatalf("сжатий %v после повтора, нужно 0", c)
	}
}

// Стенд: 200 с валидным JSON не той формы — usage тела в итоге, как в журнале.
func TestStandMisshapedReplyKeepsUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"content":[],"stop_reason":5,"usage":{"input_tokens":7,"output_tokens":3}}`)
	}))
	defer srv.Close()
	l := executor.NewAttemptLedger()
	req := probeReq(t, srv)
	req.UsageSink = l
	res, err := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}}).Run(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	p := l.Project()
	if res.InputTokens != 7 || res.OutputTokens != 3 || p.TotalInputTokens != 7 || p.OutputTokens != 3 {
		t.Fatalf("итог %d/%d, журнал %d/%d", res.InputTokens, res.OutputTokens, p.TotalInputTokens, p.OutputTokens)
	}
}
