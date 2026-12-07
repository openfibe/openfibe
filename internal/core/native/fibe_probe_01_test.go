package native_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native"
)

func probeReq(t *testing.T, srv *httptest.Server) executor.ExecRequest {
	t.Helper()
	return executor.ExecRequest{
		WorkDir: t.TempDir(),
		Prompt:  "p",
		Mode:    executor.ModeImplement,
		Timeout: 20 * time.Second,
		Profile: config.Profile{Name: "b", Kind: config.KindLocalStand, BaseURL: srv.URL, Model: "m"},
	}
}

// Зонд: 429 повторяется ровно len(RetryDelays) раз, затем итог-сбой с нулевой ошибкой Run.
func TestProbeRetry429ThenFailure(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		atomic.AddInt32(&n, 1)
		w.WriteHeader(429)
		_, _ = io.WriteString(w, "slow down")
	}))
	defer srv.Close()
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond, time.Millisecond}})
	res, err := ex.Run(t.Context(), probeReq(t, srv))
	if err != nil {
		t.Fatalf("ошибка Run должна быть nil: %v", err)
	}
	if got := atomic.LoadInt32(&n); got != 3 {
		t.Fatalf("запросов %d, ожидалось 3", got)
	}
	if !res.IsError || res.ExitCode != 1 || res.TimedOut {
		t.Fatalf("итог: %+v", res)
	}
	if len(res.RawOutput) == 0 {
		t.Fatal("RawOutput должен быть и при сбое")
	}
}

// Зонд: 400 не повторяется, код и тело есть в ResultText.
func TestProbeNoRetryOn400(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
		w.WriteHeader(400)
		_, _ = io.WriteString(w, "bad-body-marker")
	}))
	defer srv.Close()
	ex := native.New(native.Options{RetryDelays: []time.Duration{time.Millisecond, time.Millisecond}})
	res, err := ex.Run(t.Context(), probeReq(t, srv))
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&n) != 1 {
		t.Fatalf("запросов %d", n)
	}
	if !res.IsError || res.ExitCode != 1 {
		t.Fatalf("итог: %+v", res)
	}
	if !strings.Contains(res.ResultText, "400") || !strings.Contains(res.ResultText, "bad-body-marker") {
		t.Fatalf("ResultText: %q", res.ResultText)
	}
}

// Зонд: невалидный запрос — ошибка Run без обращений к сети.
func TestProbeValidationBeforeNetwork(t *testing.T) {
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&n, 1)
	}))
	defer srv.Close()
	ex := native.New(native.Options{})
	muts := map[string]func(*executor.ExecRequest){
		"model":  func(r *executor.ExecRequest) { r.Profile.Model = "" },
		"url":    func(r *executor.ExecRequest) { r.Profile.BaseURL = "" },
		"kind":   func(r *executor.ExecRequest) { r.Profile.Kind = config.KindAPI },
		"schema": func(r *executor.ExecRequest) { r.JSONSchema = "[1,2]" },
	}
	for name, mut := range muts {
		req := probeReq(t, srv)
		mut(&req)
		if _, err := ex.Run(t.Context(), req); err == nil {
			t.Fatalf("%s: ожидалась ошибка", name)
		}
	}
	if atomic.LoadInt32(&n) != 0 {
		t.Fatalf("сетевых запросов %d", n)
	}
}
