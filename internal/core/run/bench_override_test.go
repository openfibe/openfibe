package run

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// add-fibe-bench: RunSpec.ExecutorOverride (design §2).

type benchOvRecExec struct {
	inner executor.Executor
	mu    sync.Mutex
	reqs  []executor.ExecRequest
}

func (r *benchOvRecExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return r.inner.Run(ctx, req)
}

type benchOvCountProber struct {
	mu    sync.Mutex
	calls int
	res   *stand.ProbeResult
}

func (p *benchOvCountProber) Probe(ctx context.Context, prof config.Profile) (*stand.ProbeResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	return p.res, nil
}

func TestExecutorOverrideNativeOverCLIProfile(t *testing.T) {
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, "bench-ov-native")
	spec.ExecutorOverride = config.ExecutorNative
	rec := &benchOvRecExec{inner: winnerExec()}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	local, paid := 0, 0
	for _, req := range rec.reqs {
		switch req.Profile.Lane {
		case config.LaneFree:
			local++
			if req.Profile.Executor != config.ExecutorNative {
				t.Fatalf("запрос локальной полосы с исполнителем %q", req.Profile.Executor)
			}
		case config.LanePaid:
			paid++
			if req.Profile.Executor == config.ExecutorNative {
				t.Fatal("платный профиль не должен получать переопределение")
			}
		}
	}
	if local == 0 || paid == 0 {
		t.Fatalf("ожидались запросы обеих полос: локальных %d, платных %d", local, paid)
	}
	m := readReportMap(t, rep.RunDir)
	if got := m["local_executor"]; got != config.ExecutorNative {
		t.Fatalf("local_executor = %v", got)
	}
	cands, _ := m["candidates"].([]any)
	if len(cands) == 0 {
		t.Fatal("нет кандидатов")
	}
	for _, c := range cands {
		if got := c.(map[string]any)["executor"]; got != config.ExecutorNative {
			t.Fatalf("executor кандидата = %v", got)
		}
	}
}

func TestExecutorOverrideEmptyKeepsProfile(t *testing.T) {
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, "bench-ov-empty")
	rec := &benchOvRecExec{inner: winnerExec()}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if got := readReportMap(t, rep.RunDir)["local_executor"]; got != config.ExecutorNative {
		t.Fatalf("local_executor без переопределения = %v", got)
	}
}

// Сценарий «Переопределение на cli»: пустое поле само дало бы native.
func TestExecutorOverrideCLIOverDefault(t *testing.T) {
	spec := uxSpec(initDemoRepo(t), "bench-ov-cli")
	spec.ExecutorOverride = config.ExecutorCLI
	rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	m := readReportMap(t, rep.RunDir)
	if got := m["local_executor"]; got != config.ExecutorCLI {
		t.Fatalf("local_executor = %v", got)
	}
	for _, c := range m["candidates"].([]any) {
		if got := c.(map[string]any)["executor"]; got != config.ExecutorCLI {
			t.Fatalf("исполнитель кандидата = %v", got)
		}
	}
}

func TestExecutorOverrideUnknownRejectedEarly(t *testing.T) {
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, "bench-ov-bad")
	spec.ExecutorOverride = "gpt"
	rec := &benchOvRecExec{inner: winnerExec()}
	prober := &benchOvCountProber{res: uxProber().res}
	rj := &recJournal{}
	_, err := NewEngine(rec, prober).WithJournal(rj).RunTask(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "gpt") {
		t.Fatalf("ожидалась ошибка с значением gpt, получено %v", err)
	}
	if prober.calls != 0 || len(rec.reqs) != 0 || rj.calls() != 0 {
		t.Fatalf("до проверки исполнителя не должно быть вызовов: стенд %d, исполнитель %d, журнал %d", prober.calls, len(rec.reqs), rj.calls())
	}
}
