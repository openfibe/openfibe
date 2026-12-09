package native_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Зонд: без сжатия истории FullOutput остаётся nil, RawOutput заполнен.
func TestProbeFullOutputNilWithoutCondense(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"id":"m","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}})
	res, err := ex.Run(t.Context(), executor.ExecRequest{
		WorkDir: t.TempDir(), Prompt: "p", Mode: executor.ModeImplement, Timeout: 20 * time.Second,
		Profile: config.Profile{Name: "b", Kind: config.KindLocalStand, BaseURL: srv.URL, Model: "m", ContextWindow: 1000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.RawOutput) == 0 {
		t.Fatal("RawOutput пуст")
	}
	if res.FullOutput != nil {
		t.Fatalf("FullOutput без сжатия должен быть nil, получили %d байт", len(res.FullOutput))
	}
}
