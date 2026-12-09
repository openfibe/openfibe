package bench

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Остановка на первой задаче с дважды обёрнутой ошибкой; поле в JSON есть всегда.
func TestProbeStandUnavailableFirstTaskAndJSONField(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{fn: func(context.Context, run.RunSpec) (*run.RunReport, error) {
		return nil, fmt.Errorf("outer: %w", fmt.Errorf("%w: boom", run.ErrStandUnavailable))
	}}
	opts := brunOpts(t, src)
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.StandUnavailable || len(res.Tasks) != 1 || len(stub.specs) != 1 {
		t.Fatalf("результат: %+v", res)
	}

	// Нормальный бенч: поле присутствует со значением false (без omitempty).
	src2, base2, commit2 := brunSource(t)
	ok := &brunStub{fn: func(_ context.Context, s run.RunSpec) (*run.RunReport, error) { return brunGreenReport(s), nil }}
	opts2 := brunOpts(t, src2)
	if _, err := Run(context.Background(), ok, brunTasks(base2, commit2, "t1"), opts2); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(opts2.OutDir, ResultFile))
	if !strings.Contains(string(raw), "\"stand_unavailable\"") {
		t.Fatalf("поле stand_unavailable обязано быть в JSON: %s", raw)
	}
}
