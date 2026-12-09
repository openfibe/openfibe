package bench

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

// Тесты change bench-stop-on-stand-unavailable: остановка бенча при недоступном
// стенде и текст ошибки прерванной задачи.

func bsuStandErr() error {
	return fmt.Errorf("%w: model server http://127.0.0.1:8004 is unavailable: connection refused", run.ErrStandUnavailable)
}

func bsuSaved(t *testing.T, opts Options) *Result {
	t.Helper()
	saved, err := ReadResult(filepath.Join(opts.OutDir, ResultFile))
	if err != nil {
		t.Fatalf("ReadResult: %v", err)
	}
	return saved
}

// Сценарий «Стенд пропал на второй задаче».
func TestBenchRunStopsOnStandUnavailable(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{fn: func(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			return nil, bsuStandErr()
		}
		return brunGreenReport(spec), nil
	}}
	opts := brunOpts(t, src)
	var done []string
	opts.OnTaskDone = func(i, total int, tr TaskResult) { done = append(done, fmt.Sprintf("%d/%d %s", i, total, tr.ID)) }
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatalf("остановка из-за стенда — не ошибка Run: %v", err)
	}
	if len(stub.specs) != 2 {
		t.Fatalf("после недоступного стенда задачи не запускаются: %d вызовов", len(stub.specs))
	}
	if !res.StandUnavailable || res.Interrupted || len(res.Tasks) != 2 {
		t.Fatalf("результат: %+v", res)
	}
	if !strings.Contains(res.Tasks[1].Error, "is unavailable: connection refused") || res.Tasks[1].ID != "t2" || res.Tasks[1].Status != "" {
		t.Fatalf("задача остановки: %+v", res.Tasks[1])
	}
	if strings.Join(done, ";") != "1/3 t1;2/3 t2" {
		t.Fatalf("OnTaskDone: %v", done)
	}
	saved := bsuSaved(t, opts)
	if !saved.StandUnavailable || saved.Interrupted || len(saved.Tasks) != 2 {
		t.Fatalf("bench.json: %+v", saved)
	}
}

// Сценарий «Обычная ошибка задачи»: бенч продолжается, признака нет.
func TestBenchRunOrdinaryErrorIsNotStandUnavailable(t *testing.T) {
	src, base, commit := brunSource(t)
	stub := &brunStub{fn: func(ctx context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			return nil, errors.New("RED не подтвердился")
		}
		return brunGreenReport(spec), nil
	}}
	opts := brunOpts(t, src)
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.StandUnavailable || len(res.Tasks) != 3 || len(stub.specs) != 3 {
		t.Fatalf("обычная ошибка не останавливает бенч: %+v", res)
	}
	if bsuSaved(t, opts).StandUnavailable {
		t.Fatalf("bench.json: stand_unavailable должен быть false")
	}
}

// Сценарий «Сигнал важнее стенда».
func TestBenchRunInterruptBeatsStandUnavailable(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			cancel()
			return nil, bsuStandErr()
		}
		return brunGreenReport(spec), nil
	}}
	opts := brunOpts(t, src)
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Interrupted || res.StandUnavailable || len(res.Tasks) != 2 {
		t.Fatalf("результат: %+v", res)
	}
	if saved := bsuSaved(t, opts); !saved.Interrupted || saved.StandUnavailable {
		t.Fatalf("bench.json: %+v", saved)
	}
}

// Сценарий «Ошибка прерванной задачи»: текст называет прерывание, а не шаг.
func TestBenchRunInterruptedTaskErrorNamesInterruption(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			cancel()
			return nil, fmt.Errorf("git add of task snapshot: %w", context.Canceled)
		}
		return brunGreenReport(spec), nil
	}}
	opts := brunOpts(t, src)
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2", "t3"), opts)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Tasks) != 2 {
		t.Fatalf("задач: %d", len(res.Tasks))
	}
	t2 := res.Tasks[1]
	if t2.Error != "run interrupted: context canceled" || t2.Status != string(run.StatusInterrupted) {
		t.Fatalf("прерванная задача: error=%q status=%q", t2.Error, t2.Status)
	}
	if res.Tasks[0].Error != "" {
		t.Fatalf("завершённая до сигнала задача ошибки не получает: %q", res.Tasks[0].Error)
	}
	saved := bsuSaved(t, opts)
	if !saved.Interrupted || saved.StandUnavailable || saved.Tasks[1].Error != "run interrupted: context canceled" {
		t.Fatalf("bench.json: %+v", saved)
	}
}

// Сценарий «Ошибка не про отмену при отменённом контексте»: честная ошибка задачи сохраняет текст.
func TestBenchRunInterruptedKeepsUnrelatedError(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			cancel()
			return nil, errors.New("RED was not confirmed")
		}
		return brunGreenReport(spec), nil
	}}
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2", "t3"), brunOpts(t, src))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Tasks) != 2 || res.Tasks[1].Error != "RED was not confirmed" || res.Tasks[1].Status != string(run.StatusInterrupted) {
		t.Fatalf("задача с ошибкой не про отмену: %+v", res.Tasks)
	}
}

// Сценарий «Задача без ошибки при отменённом контексте»: поле error пусто, статус INTERRUPTED.
func TestBenchRunInterruptedTaskWithoutErrorStaysClean(t *testing.T) {
	src, base, commit := brunSource(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &brunStub{fn: func(c context.Context, spec run.RunSpec) (*run.RunReport, error) {
		if spec.TaskID == "t2" {
			cancel()
		}
		return brunGreenReport(spec), nil
	}}
	res, err := Run(ctx, stub, brunTasks(base, commit, "t1", "t2", "t3"), brunOpts(t, src))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.Tasks) != 2 || res.Tasks[1].Error != "" || res.Tasks[1].Status != string(run.StatusInterrupted) {
		t.Fatalf("задача без ошибки: %+v", res.Tasks)
	}
}

// Сценарий «Признак остановки всегда в файле».
func TestBenchResultFileAlwaysHasStandUnavailable(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	if _, err := Run(context.Background(), &brunStub{}, brunTasks(base, commit, "t1"), opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(opts.OutDir, ResultFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"stand_unavailable": false`) {
		t.Fatalf("bench.json без поля stand_unavailable:\n%s", data)
	}
}

// Сценарий «Файл без признака»: bench.json прежних версий читается, признак ложен.
func TestBenchResultFileWithoutStandUnavailable(t *testing.T) {
	path := filepath.Join(t.TempDir(), ResultFile)
	if err := os.WriteFile(path, []byte(`{"executor":"cli","slider":"balanced","n":3,"interrupted":false,"tasks":[],"summary":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ReadResult(path)
	if err != nil {
		t.Fatalf("ReadResult: %v", err)
	}
	if res.StandUnavailable {
		t.Fatalf("признак в файле без поля должен быть ложным")
	}
}
