package main

import (
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

func TestProbeFormatEventLines(t *testing.T) {
	ts := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)

	s := formatEvent(run.Event{
		Time: ts, Kind: run.EventCandidateDone, Index: 1, Lens: swarm.LensSurgical,
		Candidate: &swarm.CandidateResult{Index: 1, Lens: swarm.LensSurgical, GatePassed: true, Duration: 59*time.Second + 600*time.Millisecond},
	})
	if !strings.Contains(s, "1m0s") || !strings.Contains(s, "gate=green") || strings.Contains(s, "gate=red") || strings.Contains(s, "\n") {
		t.Fatalf("округление до 1m0s и gate=green: %q", s)
	}

	s = formatEvent(run.Event{Time: ts, Kind: run.EventCandidateStart, Index: 4, Lens: swarm.LensBoundary})
	if !strings.HasPrefix(s, "[03:04:05]") || !strings.Contains(s, "c4") || !strings.Contains(s, "boundary") {
		t.Fatalf("строка старта кандидата: %q", s)
	}

	s = formatEvent(run.Event{Time: ts, Kind: run.EventTaskDone, Status: run.StatusNeedsHuman, Reason: "причина"})
	if !strings.HasPrefix(s, "[03:04:05]") || !strings.Contains(s, "NEEDS_HUMAN") || strings.Contains(s, "\n") {
		t.Fatalf("строка завершения: %q", s)
	}
}
