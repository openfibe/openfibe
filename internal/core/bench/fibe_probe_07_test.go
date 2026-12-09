package bench

import (
	"context"
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Отменённый контекст важнее ошибки стенда: прерывание, а не остановка из-за стенда.
func TestProbeCancelledContextBeatsStandUnavailable(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		cancel()
		return nil, fmt.Errorf("%w: down", run.ErrStandUnavailable)
	}}
	opts := brunOpts(t, src)
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Interrupted || res.StandUnavailable || len(res.Tasks) != 1 {
		t.Fatalf("результат: %+v", res)
	}
	if res.Tasks[0].Status != string(run.StatusInterrupted) {
		t.Fatalf("статус: %q", res.Tasks[0].Status)
	}
}
