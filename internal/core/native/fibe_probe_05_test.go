package native_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

// Зонд: сжатие произошло, затем запрос упал (400) — FullOutput всё равно есть и несжат.
func TestProbeFullOutputOnFailureAfterCondense(t *testing.T) {
	var n int32
	toolUse := func(id, file string, in int) string {
		return fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"m","content":[{"type":"tool_use","id":%q,"name":"read_file","input":{"path":%q}}],"stop_reason":"tool_use","usage":{"input_tokens":%d,"output_tokens":1}}`, id, file, in)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		i := atomic.AddInt32(&n, 1)
		w.Header().Set("Content-Type", "application/json")
		switch i {
		case 1:
			_, _ = fmt.Fprint(w, toolUse("t1", "big.txt", 1))
		case 2, 3:
			_, _ = fmt.Fprint(w, toolUse(fmt.Sprintf("t%d", i), "small.txt", 1))
		case 4:
			_, _ = fmt.Fprint(w, toolUse("t4", "small.txt", 701))
		default:
			w.WriteHeader(400)
			_, _ = fmt.Fprint(w, "boom")
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	big := strings.Repeat("x", 5000)
	_ = os.WriteFile(filepath.Join(dir, "big.txt"), []byte(big), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "small.txt"), []byte("s"), 0o644)
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond}})
	res, err := ex.Run(t.Context(), executor.ExecRequest{
		WorkDir: dir, Prompt: "p", Mode: executor.ModeImplement, Timeout: 20 * time.Second,
		Profile: config.Profile{Name: "b", Kind: config.KindLocalStand, BaseURL: srv.URL, Model: "m", ContextWindow: 1000},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError {
		t.Fatalf("ожидали сбой: %+v", res.ResultText)
	}
	if !strings.Contains(string(res.RawOutput), "[output condensed: ") || strings.Contains(string(res.RawOutput), big) {
		t.Fatal("RawOutput должен быть сжат")
	}
	if !strings.Contains(string(res.FullOutput), big) || strings.Contains(string(res.FullOutput), "[output condensed: ") {
		t.Fatal("FullOutput при сбое после сжатия должен быть полным")
	}
}
