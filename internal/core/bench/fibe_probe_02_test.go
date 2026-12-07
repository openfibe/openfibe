package bench_test

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/openfibe/openfibe/internal/core/bench"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
)

func probeNear(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: значения нет, ожидалось %v", name, want)
	}
	if math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s = %v, ожидалось %v", name, *got, want)
	}
}

func TestProbeNewTaskResultWinnerIndexZeroNotAccepted(t *testing.T) {
	rep := &run.RunReport{
		Status: run.StatusNeedsHuman,
		Judge:  &selector.JudgeVerdict{Verdict: "winner", WinnerIndex: 0},
	}
	tr := bench.NewTaskResult("t1", rep, nil)
	if tr.JudgeAccepted {
		t.Fatal("winner с индексом 0 не должен считаться принятым")
	}
	if tr.JudgeVerdict != "winner" {
		t.Fatalf("вердикт = %q", tr.JudgeVerdict)
	}
	if tr.Error != "" {
		t.Fatalf("отчёт без ошибки не должен давать error: %q", tr.Error)
	}
}

func TestProbeNewTaskResultNoJudgeNoProbes(t *testing.T) {
	tr := bench.NewTaskResult("t1", &run.RunReport{Status: run.StatusNeedsHuman}, nil)
	if tr.JudgeVerdict != "" || tr.JudgeAccepted || tr.ProbesTotal != 0 || tr.ProbesPassed != 0 || tr.Candidates != 0 {
		t.Fatalf("пустой отчёт: %+v", tr)
	}
}

func TestProbeNewTaskResultNilReportWithError(t *testing.T) {
	tr := bench.NewTaskResult("t9", nil, errors.New("RED не подтвердился"))
	if tr.ID != "t9" || tr.Error == "" {
		t.Fatalf("%+v", tr)
	}
}

func TestProbeSummarizeEmpty(t *testing.T) {
	s := bench.Summarize(nil)
	if s.Tasks != 0 || s.Errors != 0 || s.PassAt1 != nil || s.PassAtN != nil ||
		s.JudgeAcceptRate != nil || s.ProbeCompleteness != nil || s.MedianTaskSec != nil || s.MedianCandidateSec != nil {
		t.Fatalf("пустой набор: %+v", s)
	}
}

func TestProbeSummarizeMedianOddAndPooledCandidates(t *testing.T) {
	trs := []bench.TaskResult{
		{ID: "a", Candidates: 2, Green: 1, WallSec: 5, CandidateSec: []float64{1, 100}},
		{ID: "b", Candidates: 1, Green: 1, WallSec: 1, CandidateSec: []float64{50}},
		{ID: "c", Candidates: 1, Green: 0, WallSec: 9, CandidateSec: []float64{2}},
	}
	s := bench.Summarize(trs)
	probeNear(t, "median_task_sec", s.MedianTaskSec, 5)
	// значения кандидатов: 1, 2, 50, 100 → медиана (2+50)/2
	probeNear(t, "median_candidate_sec", s.MedianCandidateSec, 26)
	probeNear(t, "pass_at_1", s.PassAt1, 0.5)
	probeNear(t, "pass_at_n", s.PassAtN, 2.0/3)
}

func TestProbeSummarizeZeroCandidatesNoPassAt1(t *testing.T) {
	s := bench.Summarize([]bench.TaskResult{{ID: "a", Status: "NEEDS_HUMAN", WallSec: 3}})
	if s.PassAt1 != nil {
		t.Fatal("pass_at_1 при нуле кандидатов должен отсутствовать")
	}
	probeNear(t, "pass_at_n", s.PassAtN, 0)
}

func TestProbeSummaryJSONOmitsAbsentRatios(t *testing.T) {
	s := bench.Summarize([]bench.TaskResult{{ID: "a", Error: "boom"}})
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pass_at_1", "pass_at_n", "judge_accept_rate", "probe_completeness", "median_task_sec", "median_candidate_sec"} {
		if _, ok := m[k]; ok {
			t.Errorf("ключ %s не должен быть в JSON: %s", k, raw)
		}
	}
	if m["errors"] != float64(1) || m["tasks"] != float64(0) {
		t.Fatalf("errors/tasks: %s", raw)
	}
}
