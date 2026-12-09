package run

import (
	"context"
	"errors"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// Тесты сценариев «Ошибка опроса различима» и «Прерывание во время опроса» требования
// «Автоопределение активной модели локального стенда» (change bench-stop-on-stand-unavailable).

func suExec(calls *int) *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		*calls++
		return executor.ExecResult{ExitCode: 0}, nil
	}}
}

// Сценарий «Ошибка опроса различима», RunTask.
func TestRunTaskStandProbeFailureIsDistinguishable(t *testing.T) {
	repoDir := initDemoRepo(t)
	probeErr := errors.New("model server http://127.0.0.1:8004 is unavailable: connection refused")
	calls := 0
	rep, err := NewEngine(suExec(&calls), &stubProber{err: probeErr}).RunTask(context.Background(), uxSpec(repoDir, "su-down"))
	if rep != nil {
		t.Fatalf("при сбое опроса стенда отчёта нет, получили %+v", rep)
	}
	if !errors.Is(err, ErrStandUnavailable) {
		t.Fatalf("ошибка должна распознаваться как ErrStandUnavailable: %v", err)
	}
	if !errors.Is(err, probeErr) {
		t.Fatalf("цепочка исходной ошибки опроса потеряна: %v", err)
	}
	want := "query local model server: model server http://127.0.0.1:8004 is unavailable: connection refused"
	if err.Error() != want {
		t.Fatalf("текст ошибки:\n%q\nожидали\n%q", err.Error(), want)
	}
	if calls != 0 {
		t.Fatalf("агенты не запускаются, вызовов %d", calls)
	}
}

// suCancelProber — опрос стенда, во время которого пришёл сигнал: отменяет контекст и возвращает ошибку.
type suCancelProber struct {
	cancel context.CancelFunc
}

func (p *suCancelProber) Probe(ctx context.Context, prof config.Profile) (*stand.ProbeResult, error) {
	p.cancel()
	return nil, errors.New("опрос оборван")
}

// Сценарий «Прерывание во время опроса», RunTask.
func TestRunTaskStandProbeInterruptedIsNotStandUnavailable(t *testing.T) {
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, err := NewEngine(suExec(&calls), &suCancelProber{cancel: cancel}).RunTask(ctx, uxSpec(repoDir, "su-int"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку прерывания: %v", err)
	}
	if errors.Is(err, ErrStandUnavailable) {
		t.Fatalf("прерывание не должно распознаваться как недоступный стенд: %v", err)
	}
}

// Сценарий «Ошибка опроса различима», PlanTask.
func TestPlanTaskStandProbeFailureIsDistinguishable(t *testing.T) {
	repoDir := initDemoRepo(t)
	probeErr := errors.New("model server http://127.0.0.1:8004 is unavailable: connection refused")
	calls := 0
	saved, err := NewEngine(suExec(&calls), &stubProber{err: probeErr}).PlanTask(context.Background(), plSpec(repoDir, "su-plan"))
	if saved != nil {
		t.Fatalf("при сбое опроса стенда плана нет, получили %+v", saved)
	}
	if !errors.Is(err, ErrStandUnavailable) || !errors.Is(err, probeErr) {
		t.Fatalf("ошибка должна распознаваться как ErrStandUnavailable и нести исходную: %v", err)
	}
	want := "query local model server: model server http://127.0.0.1:8004 is unavailable: connection refused"
	if err.Error() != want {
		t.Fatalf("текст ошибки:\n%q\nожидали\n%q", err.Error(), want)
	}
	if calls != 0 {
		t.Fatalf("планировщик не запускается, вызовов %d", calls)
	}
}

// Сценарий «Прерывание во время опроса», PlanTask.
func TestPlanTaskStandProbeInterruptedIsNotStandUnavailable(t *testing.T) {
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	_, err := NewEngine(suExec(&calls), &suCancelProber{cancel: cancel}).PlanTask(ctx, plSpec(repoDir, "su-plan-int"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали ошибку прерывания: %v", err)
	}
	if errors.Is(err, ErrStandUnavailable) {
		t.Fatalf("прерывание не должно распознаваться как недоступный стенд: %v", err)
	}
}
