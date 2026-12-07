package bench

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-fibe-bench: результат задачи и сводка (design §5, §6).

func bmetCand(idx int, lane config.Lane, green bool, dq gate.DQReason, dur time.Duration) swarm.CandidateResult {
	return swarm.CandidateResult{Index: idx, Lane: lane, GatePassed: green, DQ: dq, Duration: dur}
}

func bmetEq(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: нет значения, ожидалось %v", name, want)
	}
	if math.Abs(*got-want) > 1e-9 {
		t.Fatalf("%s = %v, ожидалось %v", name, *got, want)
	}
}

func TestNewTaskResultTwoGreen(t *testing.T) {
	rep := &run.RunReport{
		Status: run.StatusReadyForReview,
		RunDir: "/x/.fibe/runs/t1",
		Candidates: []swarm.CandidateResult{
			bmetCand(1, config.LaneFree, true, "", 10*time.Second),
			bmetCand(2, config.LaneFree, true, "", 20*time.Second),
			bmetCand(3, config.LaneFree, true, gate.DQTestTampered, 30*time.Second),
		},
		Judge:       &selector.JudgeVerdict{Verdict: "winner", WinnerIndex: 2},
		WinnerIndex: 2,
		Probes: &selector.ProbeMatrix{
			FileNames: []string{"a", "b", "c", "d"},
			Results: map[string]map[int]string{
				"a": {2: "pass"}, "b": {2: "pass"}, "c": {2: "pass"}, "d": {2: "fail", 1: "pass"},
			},
		},
		WallSeconds:    42,
		PaidCalls:      2,
		LocalInTokens:  100,
		LocalOutTokens: 50,
	}
	tr := NewTaskResult("t1", rep, nil)
	if tr.ID != "t1" || tr.Status != string(run.StatusReadyForReview) || tr.Error != "" || tr.RunDir != rep.RunDir {
		t.Fatalf("поля задачи: %+v", tr)
	}
	if tr.Candidates != 3 || tr.Green != 2 || tr.DQ != 1 || tr.TimedOut != 0 {
		t.Fatalf("кандидаты: %+v", tr)
	}
	if tr.JudgeVerdict != "winner" || !tr.JudgeAccepted {
		t.Fatalf("судья: %+v", tr)
	}
	if tr.ProbesTotal != 4 || tr.ProbesPassed != 3 {
		t.Fatalf("зонды: %d/%d", tr.ProbesPassed, tr.ProbesTotal)
	}
	if len(tr.CandidateSec) != 3 || tr.CandidateSec[0] != 10 || tr.CandidateSec[2] != 30 {
		t.Fatalf("длительности: %v", tr.CandidateSec)
	}
	if tr.WallSec != 42 || tr.PaidCalls != 2 || tr.LocalInTokens != 100 || tr.LocalOutTokens != 50 {
		t.Fatalf("время и вызовы: %+v", tr)
	}
}

func TestNewTaskResultPaidCandidateExcluded(t *testing.T) {
	rep := &run.RunReport{
		Status: run.StatusReadyForReview,
		Candidates: []swarm.CandidateResult{
			bmetCand(1, config.LaneFree, true, "", time.Second),
			bmetCand(2, config.LaneFree, false, "", time.Second),
			bmetCand(3, config.LanePaid, true, "", time.Second),
		},
	}
	if tr := NewTaskResult("t", rep, nil); tr.Candidates != 2 || tr.Green != 1 || len(tr.CandidateSec) != 2 {
		t.Fatalf("платный кандидат посчитан: %+v", tr)
	}
}

func TestNewTaskResultTimedOutAndRejectedWinner(t *testing.T) {
	c := bmetCand(1, config.LaneFree, false, "", time.Minute)
	c.TimedOut = true
	rep := &run.RunReport{
		Status:     run.StatusNeedsHuman,
		Candidates: []swarm.CandidateResult{c},
		Judge:      &selector.JudgeVerdict{Verdict: "all_incomplete"},
	}
	tr := NewTaskResult("t", rep, nil)
	if tr.TimedOut != 1 || tr.JudgeAccepted || tr.JudgeVerdict != "all_incomplete" || tr.Error != "" {
		t.Fatalf("таймаут и отказ судьи: %+v", tr)
	}
}

func TestNewTaskResultError(t *testing.T) {
	tr := NewTaskResult("t", nil, errors.New("RED не подтвердился"))
	if tr.Error != "RED не подтвердился" || tr.ID != "t" {
		t.Fatalf("ошибка задачи: %+v", tr)
	}
	rep := &run.RunReport{Status: run.StatusNeedsHuman, Candidates: []swarm.CandidateResult{bmetCand(1, config.LaneFree, true, "", time.Second)}}
	tr = NewTaskResult("t", rep, errors.New("сбой"))
	if tr.Error != "сбой" || tr.Status != string(run.StatusNeedsHuman) || tr.Candidates != 1 {
		t.Fatalf("ошибка с отчётом — поля отчёта переносятся: %+v", tr)
	}
}

func bmetTR(id string, cands, green int, verdict string, accepted bool, pTotal, pPassed int, wall float64) TaskResult {
	return TaskResult{ID: id, Status: "READY_FOR_REVIEW", Candidates: cands, Green: green, JudgeVerdict: verdict,
		JudgeAccepted: accepted, ProbesTotal: pTotal, ProbesPassed: pPassed, WallSec: wall,
		CandidateSec: []float64{wall}}
}

func TestSummarizeThreeTasks(t *testing.T) {
	s := Summarize([]TaskResult{
		bmetTR("t1", 3, 2, "winner", true, 4, 4, 10),
		bmetTR("t2", 3, 0, "all_incomplete", false, 0, 0, 30),
		bmetTR("t3", 3, 1, "", false, 2, 1, 20),
	})
	if s.Tasks != 3 || s.Errors != 0 || s.Candidates != 9 || s.Green != 3 || s.Judged != 2 || s.JudgeAccepted != 1 {
		t.Fatalf("сводка: %+v", s)
	}
	bmetEq(t, "pass_at_1", s.PassAt1, 3.0/9)
	bmetEq(t, "pass_at_n", s.PassAtN, 2.0/3)
	bmetEq(t, "judge_accept_rate", s.JudgeAcceptRate, 0.5)
	bmetEq(t, "probe_completeness", s.ProbeCompleteness, 5.0/6)
	bmetEq(t, "median_task_sec", s.MedianTaskSec, 20)
	bmetEq(t, "median_candidate_sec", s.MedianCandidateSec, 20)
}

func TestSummarizeErrorTaskExcluded(t *testing.T) {
	bad := TaskResult{ID: "t3", Error: "сбой", Candidates: 3, Green: 3, WallSec: 1000}
	s := Summarize([]TaskResult{
		bmetTR("t1", 2, 1, "", false, 0, 0, 10),
		bmetTR("t2", 2, 0, "", false, 0, 0, 30),
		bad,
	})
	if s.Tasks != 2 || s.Errors != 1 || s.Candidates != 4 {
		t.Fatalf("ошибочная задача в метриках: %+v", s)
	}
	bmetEq(t, "pass_at_n", s.PassAtN, 0.5)
	bmetEq(t, "median_task_sec", s.MedianTaskSec, 20)
}

func TestSummarizeNoJudgeNoProbes(t *testing.T) {
	s := Summarize([]TaskResult{bmetTR("t1", 2, 1, "", false, 0, 0, 10)})
	if s.JudgeAcceptRate != nil || s.ProbeCompleteness != nil {
		t.Fatalf("без судьи и зондов значений быть не должно: %+v", s)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(data, &m)
	if _, ok := m["judge_accept_rate"]; ok {
		t.Fatalf("judge_accept_rate в JSON: %s", data)
	}
	if _, ok := m["probe_completeness"]; ok {
		t.Fatalf("probe_completeness в JSON: %s", data)
	}
	if _, ok := m["pass_at_1"]; !ok {
		t.Fatalf("pass_at_1 нет в JSON: %s", data)
	}
}

func TestSummarizeAllErrors(t *testing.T) {
	s := Summarize([]TaskResult{{ID: "a", Error: "x"}, {ID: "b", Error: "y"}})
	if s.Errors != 2 || s.Tasks != 0 {
		t.Fatalf("сводка: %+v", s)
	}
	if s.PassAt1 != nil || s.PassAtN != nil || s.MedianTaskSec != nil {
		t.Fatalf("без задач значений быть не должно: %+v", s)
	}
}

func TestSummarizeJudgeUnavailableNotError(t *testing.T) {
	rep := &run.RunReport{
		Status: run.StatusJudgeUnavailable,
		Candidates: []swarm.CandidateResult{
			bmetCand(1, config.LaneFree, true, "", time.Second),
			bmetCand(2, config.LaneFree, false, "", time.Second),
			bmetCand(3, config.LaneFree, false, "", time.Second),
		},
	}
	s := Summarize([]TaskResult{NewTaskResult("t", rep, nil)})
	if s.Errors != 0 || s.Tasks != 1 || s.Judged != 0 {
		t.Fatalf("JUDGE_UNAVAILABLE: %+v", s)
	}
	bmetEq(t, "pass_at_1", s.PassAt1, 1.0/3)
	bmetEq(t, "pass_at_n", s.PassAtN, 1)
	if s.JudgeAcceptRate != nil {
		t.Fatalf("judge_accept_rate без вердиктов: %v", *s.JudgeAcceptRate)
	}
}

func TestSummarizeMedianEven(t *testing.T) {
	s := Summarize([]TaskResult{
		bmetTR("a", 1, 1, "", false, 0, 0, 10),
		bmetTR("b", 1, 1, "", false, 0, 0, 20),
	})
	bmetEq(t, "median_task_sec", s.MedianTaskSec, 15)
}
