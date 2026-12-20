package chat_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
)

// Итог неудачной пробы уходит бесплатному оркестратору, а его стенд молчит: прогон уже
// на карточке, и решение пользователя, принятое за это время, не затирается.

// sdlHang — проект с красной пробой, чей стенд зависает на /v1/models после неё. Каждый
// зависший запрос приходит в asked и кончается ошибкой, когда его канал закрывают.
func sdlHang(t *testing.T) (e *chtEnv, g *swmEngine, hang *atomic.Bool, asked chan chan struct{}, id string, r history.Run) {
	t.Helper()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду"), chtText("понял")))
	hang, asked = &atomic.Bool{}, make(chan chan struct{}, 8)
	stop := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && hang.Load():
			c := make(chan struct{})
			asked <- c
			select {
			case <-c:
			case <-stop: // тест кончился: сервер ждёт все запросы
			}
			w.WriteHeader(http.StatusInternalServerError)
		case r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen-test","meta":{"n_ctx":32768}}]}`))
		default:
			st.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(stop) })
	e, g, _, _ = stlNew(t, st, stlMaven, false, nil)
	old := e.load
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := old(repo)
		p := cfg.Profiles["local"]
		p.BaseURL, p.Model = srv.URL, "" // модель узнаётся у стенда
		cfg.Profiles["local"] = p
		return cfg, err
	}
	e.restart()
	over := make(chan struct{})
	g.try = func(_ context.Context, spec run.TrySpec) (run.TryResult, error) {
		<-over
		hang.Store(true)
		return run.TryResult{Step: run.TryStepCheck, Command: spec.Toolchain.Check, ExitCode: 1, Output: "red"}, nil
	}
	id = e.create()
	r = stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	e.ended(id, 1)
	close(over)
	return e, g, hang, asked, id, r
}

func TestSwarmTrialDeliveryKeepsDecision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for _, tt := range []struct {
		name string
		act  func(e *chtEnv, id string, run int64) error
	}{
		{"use anyway", func(e *chtEnv, id string, run int64) error { return e.svc.AcceptSwarmToolchain(ctx, id, run) }},
		{"decline", func(e *chtEnv, id string, run int64) error { return e.svc.RejectSwarm(ctx, id, run, "не надо") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e, _, hang, asked, id, r := sdlHang(t)
			first := <-asked
			e.must(tt.act(e, id, r.ID))
			hang.Store(false)
			close(first)
			time.Sleep(300 * time.Millisecond)
			got, err := e.store.GetRun(ctx, id, r.ID)
			e.must(err)
			if got.State == history.RunProposed {
				t.Errorf("решение пользователя затёрто: %+v", got)
			}
		})
	}
}

func TestSwarmTrialDeliveryKeepsEdits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g, hang, asked, id, r := sdlHang(t)
	first := <-asked
	e.must(e.svc.EditSwarm(ctx, id, r.ID, "новая задача", "cheap"))
	e.must(e.svc.EditSwarmToolchain(ctx, id, r.ID, chat.SwarmToolchain{ToolchainConfig: config.ToolchainConfig{Check: "./mvnw verify", Tests: []string{"src/test/**", "e2e/src/test/**"}}}))
	hang.Store(false)
	close(first)
	time.Sleep(300 * time.Millisecond)
	got, err := e.store.GetRun(ctx, id, r.ID)
	e.must(err)
	if got.Task != "новая задача" || got.Slider != "cheap" || stlToolchainOf(t, got).Check != "./mvnw verify" {
		t.Fatalf("правка затёрта: %+v", got)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	for deadline := time.Now().Add(chtWait); len(g.tried()) < 2 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if tries := g.tried(); len(tries) != 2 || tries[1].Toolchain.Check != "./mvnw verify" {
		t.Errorf("проба не того набора: %+v", tries)
	}
}

// Прогон никто не трогал: итог, который не ушёл, остаётся за следующим ходом.
func TestSwarmTrialDeliveryFailedWaitsForNextTurn(t *testing.T) {
	t.Parallel()
	e, _, hang, asked, id, r := sdlHang(t)
	first := <-asked
	close(first)
	stlSettle(e, id, r.ID, "итог снова не передан", func(r history.Run) bool { return r.State == history.RunProposed && !r.Noted })
	hang.Store(false)
}

// Набор записан в конфиг, пока шла проба: зелёная проба его не затирает.
func TestSwarmToolchainAppearedDuringTrial(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", stlCall)), chtText("жду")))
	e, g, store, _ := stlNew(t, st, stlMaven, true, nil)
	g.try = func(context.Context, run.TrySpec) (run.TryResult, error) {
		store.set(&config.ToolchainConfig{Name: "go"})
		return run.TryResult{Passed: true, Step: run.TryStepCheck}, nil
	}
	id := e.create()
	r := stlCardRun(e, id, 1)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	got := stlSettle(e, id, r.ID, "набор стёрт", func(r history.Run) bool { return r.State == history.RunProposed && len(r.Toolchain) == 0 })
	if !strings.Contains(got.Error, "go") {
		t.Errorf("причина: %q", got.Error)
	}
	if tc, _ := store.snapshot(); store.count() != 0 || tc.Name != "go" || len(g.calls()) != 0 {
		t.Errorf("записи %d, набор %+v, прогоны %d", store.count(), tc, len(g.calls()))
	}
	// Подтверждение снимает причину прошлого возврата.
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	if got := stlSettle(e, id, r.ID, "прогон пошёл", func(r history.Run) bool { return r.State != history.RunProposed }); got.Error != "" && got.State == history.RunQueued {
		t.Errorf("старая причина осталась: %+v", got)
	}
}
