package main

import (
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestFormatEventCandidateDone(t *testing.T) {
	ts := time.Date(2026, 12, 4, 21, 5, 7, 0, time.Local)
	ev := run.Event{
		Time:   ts,
		TaskID: "add-x",
		Kind:   run.EventCandidateDone,
		Index:  2,
		Lens:   swarm.LensContract,
		Candidate: &swarm.CandidateResult{
			Index:      2,
			Lens:       swarm.LensContract,
			GatePassed: true,
			Duration:   3*time.Minute + 12*time.Second + 400*time.Millisecond,
		},
	}
	s := formatEvent(ev)
	if !strings.HasPrefix(s, "[21:05:07]") {
		t.Fatalf("строка должна начинаться с [21:05:07], получили %q", s)
	}
	for _, want := range []string{"c2", "contract", "gate=green", "3m12s"} {
		if !strings.Contains(s, want) {
			t.Fatalf("строка %q должна содержать %q", s, want)
		}
	}
	if strings.Contains(s, "\n") {
		t.Fatalf("formatEvent возвращает одну строку без перевода строки: %q", s)
	}
}

func TestFormatEventCandidateDoneRedGate(t *testing.T) {
	ev := run.Event{
		Time:      time.Date(2026, 12, 4, 9, 0, 1, 0, time.Local),
		Kind:      run.EventCandidateDone,
		Index:     3,
		Lens:      swarm.LensBoundary,
		Candidate: &swarm.CandidateResult{Index: 3, Lens: swarm.LensBoundary, GatePassed: false, DQ: "DQ_TEST_TAMPERED"},
	}
	s := formatEvent(ev)
	for _, want := range []string{"[09:00:01]", "c3", "boundary", "gate=red", "DQ_TEST_TAMPERED"} {
		if !strings.Contains(s, want) {
			t.Fatalf("строка %q должна содержать %q", s, want)
		}
	}
}

func TestFormatEventStageAndTaskDone(t *testing.T) {
	ts := time.Date(2026, 12, 4, 21, 10, 0, 0, time.Local)
	stage := formatEvent(run.Event{Time: ts, Kind: run.EventStageStart, Stage: run.StageJudge})
	if !strings.HasPrefix(stage, "[21:10:00]") || !strings.Contains(stage, "judge") {
		t.Fatalf("строка начала шага: %q", stage)
	}
	done := formatEvent(run.Event{Time: ts, Kind: run.EventTaskDone, Status: run.StatusJudgeUnavailable, Reason: "weekly limit"})
	if !strings.Contains(done, "JUDGE_UNAVAILABLE") {
		t.Fatalf("строка завершения должна содержать статус: %q", done)
	}
}

func TestExitCodeFor(t *testing.T) {
	cases := map[run.Status]int{
		run.StatusReadyForReview:         0,
		run.StatusReadyForReviewUnjudged: 0,
		run.StatusNeedsHuman:             1,
		run.StatusJudgeUnavailable:       3,
	}
	for st, want := range cases {
		if got := exitCodeFor(st); got != want {
			t.Fatalf("exitCodeFor(%s) = %d, ожидали %d", st, got, want)
		}
	}
}

func TestSelectHint(t *testing.T) {
	hint := selectHint(&run.RunReport{TaskID: "add-x", Status: run.StatusJudgeUnavailable, JudgeUnavailable: "You've hit your weekly limit"})
	if !strings.Contains(hint, "fibe select add-x") {
		t.Fatalf("подсказка должна содержать команду fibe select add-x: %q", hint)
	}
	if !strings.Contains(hint, "weekly limit") {
		t.Fatalf("подсказка должна содержать причину отказа: %q", hint)
	}
	if h := selectHint(&run.RunReport{TaskID: "add-x", Status: run.StatusReadyForReview}); h != "" {
		t.Fatalf("для статуса кроме JUDGE_UNAVAILABLE подсказка пуста, получили %q", h)
	}
}

// Платный вызов в терминале — строкой с итогом задачи (add-gui 5.6).
func TestFormatEventPaidCall(t *testing.T) {
	ev := run.Event{Time: time.Date(2026, 12, 12, 9, 0, 1, 0, time.Local), Kind: run.EventPaidCall, PaidCalls: 3}
	if s := formatEvent(ev); s != "[09:00:01] paid calls: 3" {
		t.Fatalf("строка: %q", s)
	}
}
