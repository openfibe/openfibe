package stand

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestProbeKnownModel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"qwen/qwen4-35b-a3b"}]}`))
	}))
	defer srv.Close()

	prof := config.Profile{
		Name:    "basalt",
		Kind:    config.KindLocalStand,
		Family:  "local",
		Lane:    config.LaneFree,
		BaseURL: srv.URL,
		Models: map[string]config.StandModel{
			"qwen/qwen4-35b-a3b": {Family: "qwen", OptimalJobs: 3},
		},
	}

	res, err := NewClient(srv.Client()).Probe(context.Background(), prof)
	if err != nil {
		t.Fatalf("Probe вернул ошибку: %v", err)
	}
	if !res.Known || res.OptimalJobs != 3 || res.Family != "qwen" || res.Warning != "" {
		t.Fatalf("неожиданный результат Probe: %+v", res)
	}
}

func TestProbeUnknownModelFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"thinkingmachines/inkling-3-mini"}]}`))
	}))
	defer srv.Close()

	prof := config.Profile{
		Name:    "basalt",
		Kind:    config.KindLocalStand,
		Lane:    config.LaneFree,
		BaseURL: srv.URL,
	}

	res, err := NewClient(srv.Client()).Probe(context.Background(), prof)
	if err != nil {
		t.Fatalf("Probe вернул ошибку: %v", err)
	}
	if res.Known {
		t.Fatalf("модель не должна помечаться как known")
	}
	if res.OptimalJobs != 1 {
		t.Fatalf("ожидали безопасный фолбэк optimal_jobs=1, получили %d", res.OptimalJobs)
	}
	if res.Family != "inkling" {
		t.Fatalf("ожидали family=inkling, получили %q", res.Family)
	}
	if !strings.Contains(res.Warning, "fibe doctor") {
		t.Fatalf("ожидали предупреждение про fibe doctor, получили %q", res.Warning)
	}
}

func TestProbeUnavailableStand(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	prof := config.Profile{Name: "basalt", BaseURL: srv.URL}
	if _, err := NewClient(srv.Client()).Probe(context.Background(), prof); err == nil {
		t.Fatalf("ожидали ошибку при HTTP 503 от стенда")
	}
}
