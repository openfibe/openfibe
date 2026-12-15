package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
)

// add-gui 3.1: ход агента в stderr fibe run не печатается — ни строки, ни пустой строки.
func TestAgentProgressNotPrinted(t *testing.T) {
	var buf bytes.Buffer
	print := printEventProgressTo(&buf)
	ts := time.Date(2026, 12, 12, 21, 5, 7, 0, time.Local)
	print(run.Event{Time: ts, Kind: run.EventAgentProgress, Role: run.RoleCandidate, Index: 2, Progress: &executor.AgentProgress{Tool: "edit_file", Target: "a.go"}})
	print(run.Event{Time: ts, Kind: run.EventAgentProgress, Role: run.RoleCandidate, Index: 2, Progress: &executor.AgentProgress{ContextUsed: 10, Window: 100}})
	print(run.Event{Time: ts, Kind: run.EventStageUsage, Stage: run.StagePlan, InputTokens: 5, OutputTokens: 1})
	if buf.Len() != 0 {
		t.Fatalf("напечатано %q", buf.String())
	}
	print(run.Event{Time: ts, Kind: run.EventStageStart, Stage: run.StageSwarm})
	if buf.String() != "[21:05:07] step: swarm\n" {
		t.Fatalf("строка шага: %q", buf.String())
	}
}

// Ревью этапа 5, дельта cli-run «Живой прогресс»: платный вызов — строка с итогом
// платных вызовов задачи.
func TestPaidCallProgressLine(t *testing.T) {
	var buf bytes.Buffer
	print := printEventProgressTo(&buf)
	print(run.Event{Time: time.Date(2026, 12, 12, 21, 5, 7, 0, time.Local), Kind: run.EventPaidCall, PaidCalls: 2})
	if buf.String() != "[21:05:07] paid calls: 2\n" {
		t.Fatalf("строка: %q", buf.String())
	}
}
