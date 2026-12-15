package main

import (
	"errors"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Проба: formatEvent, selectHint, unsavedReportNote — точные английские строки.
func TestProbe13EventAndHintMessages(t *testing.T) {
	ts := time.Date(2026, 12, 4, 21, 5, 7, 0, time.Local)
	cases := []struct {
		ev   run.Event
		want string
	}{
		{run.Event{Time: ts, Kind: run.EventStageStart, Stage: "judge"}, "[21:05:07] step: judge"},
		{run.Event{Time: ts, Kind: run.EventCandidateStart, Index: 3, Lens: swarm.LensContract}, "[21:05:07] c3 [contract] start"},
		{run.Event{Time: ts, Kind: run.EventCandidateGate, Index: 2, Lens: swarm.LensContract, Waiting: true}, "[21:05:07] c2 [contract] check: waiting"},
		{run.Event{Time: ts, Kind: run.EventCandidateGate, Index: 2, Lens: swarm.LensContract}, "[21:05:07] c2 [contract] check: started"},
		{run.Event{Time: ts, Kind: run.EventCandidateDone, Index: 1, Lens: swarm.LensContract}, "[21:05:07] c1 [contract] result: no data"},
		{run.Event{Time: ts, Kind: run.EventTaskDone, Status: run.StatusJudgeUnavailable, Reason: "  a\nb  "}, "[21:05:07] task finished: JUDGE_UNAVAILABLE: a b"},
	}
	for _, c := range cases {
		if got := formatEvent(c.ev); got != c.want {
			t.Errorf("formatEvent: got %q, want %q", got, c.want)
		}
	}

	rep := &run.RunReport{TaskID: "t-9", Status: run.StatusJudgeUnavailable, JudgeUnavailable: "   "}
	want := "Judge unavailable: judge returned a refusal\nReselect from the saved patches: fibe select t-9"
	if got := selectHint(rep); got != want {
		t.Errorf("selectHint: got %q, want %q", got, want)
	}
	rep.JudgeUnavailable = "limit"
	want = "Judge unavailable: limit\nReselect from the saved patches: fibe select t-9"
	if got := selectHint(rep); got != want {
		t.Errorf("selectHint: got %q, want %q", got, want)
	}

	rep.PaidCalls, rep.MaxPaidCalls, rep.RunDir = 1, 3, "/r"
	err := errors.Join(errors.New("x"), run.ErrSaveArtifacts)
	note := unsavedReportNote(rep, err)
	wantNote := "Warning: run artifacts were not saved completely. Actual paid calls: 1 of 3; check paid_calls in /r/report.json before reselecting"
	if note != wantNote {
		t.Errorf("unsavedReportNote: got %q, want %q", note, wantNote)
	}
	if unsavedReportNote(rep, errors.New("other")) != "" {
		t.Errorf("unsavedReportNote must be empty without ErrSaveArtifacts")
	}
}
