package run

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// fix-judge-verdict (ревью): fibe select, снова не получивший ответа судьи,
// оставляет вердикт роя в отчёте и judge.json.
func TestSelectTaskRepeatUnavailableKeepsSwarmVerdict(t *testing.T) {
	repoDir := initDemoRepo(t)
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	prev, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "jv-resel"))
	if err != nil || prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовительный RunTask: status=%v err=%v", prev, err)
	}
	sel := &selectExec{answer: func() executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, err := NewEngine(sel, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "jv-resel"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable || atomic.LoadInt32(&sel.judgeCalls) != 1 {
		t.Fatalf("ожидали повторный JUDGE_UNAVAILABLE после одного вызова судьи: status=%s calls=%d", rep.Status, sel.judgeCalls)
	}
	assertSwarmVerdict(t, rep, true)
}
