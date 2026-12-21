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

// Лимит стенда действует и после смены модели.
func TestProbeProfileModelJobs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"qwen/q"}]}`))
	}))
	defer srv.Close()
	probe := func(p config.Profile) *ProbeResult {
		t.Helper()
		p.Name, p.Kind, p.Lane, p.BaseURL, p.Family = "stand", config.KindLocalStand, config.LaneFree, srv.URL, "qwen"
		res, err := NewClient(srv.Client()).Probe(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// «Модель профиля без таблицы моделей».
	if res := probe(config.Profile{Model: "qwen/q", OptimalJobs: 3}); res.OptimalJobs != 3 || res.Warning != "" || !res.Known || res.Family != "qwen" {
		t.Fatalf("profile model: %+v", res)
	}
	// «Таблица моделей важнее профиля».
	if res := probe(config.Profile{Model: "qwen/q", OptimalJobs: 3, Models: map[string]config.StandModel{"qwen/q": {OptimalJobs: 2}}}); res.OptimalJobs != 2 {
		t.Fatalf("table wins: %+v", res)
	}
	// «Неизвестная модель активна на стенде»: profile.model — другая модель.
	if res := probe(config.Profile{Model: "qwen/other", OptimalJobs: 3}); res.OptimalJobs != 3 || res.Known || res.Warning != "" || res.JobsSource != "stand" {
		t.Fatalf("other model: %+v", res)
	}
	for _, tc := range []struct {
		jobs   int
		source string
		want   int
	}{{0, "stand", 3}, {1, "model", 1}} {
		res := probe(config.Profile{OptimalJobs: 3, Models: map[string]config.StandModel{"qwen/q": {Family: "custom", OptimalJobs: tc.jobs}}})
		if res.Family != "custom" || res.OptimalJobs != tc.want || res.JobsSource != tc.source || res.Warning != "" {
			t.Fatal(res)
		}
	}
	if res := probe(config.Profile{OptimalJobs: 3}); res.Known || res.OptimalJobs != 3 {
		t.Fatal(res)
	}
	// Модель профиля без optimal_jobs — прежний безопасный лимит.
	if res := probe(config.Profile{Model: "qwen/q"}); res.OptimalJobs != 1 || res.Warning == "" {
		t.Fatalf("no jobs: %+v", res)
	}
}
