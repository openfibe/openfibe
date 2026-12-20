package codex_test

// Новые тесты изменения complete-token-accounting (tasks 1.3): исполнитель
// codex фиксирует обращения и доступный usage при успехе, сбое хода и обрыве
// без итогового события. Существующие *_test.go не меняются.

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/executor"
)

func tpRequestWithSink(t *testing.T, bin string) (executor.ExecRequest, *executor.AttemptLedger) {
	t.Helper()
	req := request(workDir(t, nil), bin, executor.ModeReadOnly)
	req.Profile.Model = "gpt-6"
	l := executor.NewAttemptLedger()
	req.UsageSink = l
	req.UsageOwner = "swarm-1"
	req.UsageRole = "candidate"
	return req, l
}

// Успех: подтверждённый итог turn.completed учитывается однократно.
func TestTPCodexSuccessOutcome(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(message, okTurn)})
	req, l := tpRequestWithSink(t, bin)
	res := mustRun(t, req)
	if res.IsError {
		t.Fatalf("успех не дал успеха: %q", res.ResultText)
	}
	p := l.Project()
	if p.Calls != 1 || p.TotalInputTokens != 120 || p.OutputTokens != 7 {
		t.Errorf("проекция: %+v", p)
	}
	if p.Completeness != executor.CompletenessComplete {
		t.Errorf("статус %q, нужен complete", p.Completeness)
	}
	if p.CountersExact {
		t.Error("скрытые повторы CLI делают счётчики неточными")
	}
}

// Сбой хода с известными частями usage: обращение сохранено, пробел — ошибкой API.
func TestTPCodexFailedTurnKeepsUsage(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(
		`{"type":"turn.failed","error":{"message":"сбой"},"usage":{"input_tokens":4,"output_tokens":1}}`)})
	req, l := tpRequestWithSink(t, bin)
	res := mustRun(t, req)
	if !res.IsError {
		t.Fatal("сбой хода обязан дать итог с IsError")
	}
	if res.InputTokens != 4 || res.OutputTokens != 1 {
		t.Errorf("частями сбоя потеряны: %d/%d, нужно 4/1", res.InputTokens, res.OutputTokens)
	}
	p := l.Project()
	if p.Calls != 1 || p.TotalInputTokens != 4 || p.OutputTokens != 1 {
		t.Errorf("проекция: %+v", p)
	}
	if p.Gaps[executor.GapAPIError] != 1 {
		t.Errorf("причина сбоя не сохранена: %v", p.Gaps)
	}
	if p.Completeness != executor.CompletenessPartial {
		t.Errorf("статус %q, нужен partial", p.Completeness)
	}
}

// Обрыв без итогового события: вызов есть, usage нет — неизвестно с причиной.
func TestTPCodexNoFinalEventIsUnknown(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(message)})
	req, l := tpRequestWithSink(t, bin)
	res := mustRun(t, req)
	_ = res
	p := l.Project()
	if p.Calls != 1 || p.CallsWithoutUsage != 1 {
		t.Errorf("проекция: %+v", p)
	}
	if p.Gaps[executor.GapStreamBroken] != 1 {
		t.Errorf("обрыв не помечен: %v", p.Gaps)
	}
	if p.Completeness != executor.CompletenessUnknown {
		t.Errorf("статус %q, нужен unknown", p.Completeness)
	}
}
