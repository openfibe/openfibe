package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// fix-judge-verdict: вердикт судьи роя не теряется на шаге repair; сбой записи judge.json.

// assertSwarmVerdict проверяет, что отчёт в памяти и report.json/judge.json несут вердикт роя.
func assertSwarmVerdict(t *testing.T, rep *RunReport, wantJudgeJSON bool) {
	t.Helper()
	if rep.Judge == nil || rep.Judge.Verdict != "all_incomplete" {
		t.Fatalf("report.Judge должен нести вердикт роя all_incomplete, получили %+v", rep.Judge)
	}
	var m struct {
		Judge *struct {
			Verdict string `json:"verdict"`
		} `json:"judge"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(rep.RunDir, "report.json"))), &m); err != nil {
		t.Fatalf("report.json: %v", err)
	}
	if m.Judge == nil || m.Judge.Verdict != "all_incomplete" {
		t.Fatalf("report.json: поле judge должно нести all_incomplete, получили %+v", m.Judge)
	}
	if wantJudgeJSON {
		j := readFile(t, filepath.Join(rep.RunDir, "judge.json"))
		if !strings.Contains(j, "all_incomplete") || !strings.Contains(j, "нет проверки переполнения") {
			t.Fatalf("judge.json должен нести вердикт роя с дефектами:\n%s", j)
		}
	}
}

func TestRunTaskRepairJudgeUnavailableKeepsSwarmVerdict(t *testing.T) {
	t.Parallel()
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
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "jv-unav"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable || rep.Repair == nil || !rep.Repair.GatePassed {
		t.Fatalf("ожидали JUDGE_UNAVAILABLE после зелёного repair(1): status=%s repair=%+v", rep.Status, rep.Repair)
	}
	assertSwarmVerdict(t, rep, true)
}

func TestRunTaskRepairJudgeMalformedKeepsSwarmVerdict(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "jv-bad"))
	if err == nil {
		t.Fatalf("неразбираемый ответ доступного судьи repair-кандидата должен оставаться ошибкой выполнения")
	}
	if rep == nil {
		t.Fatalf("отчёт должен возвращаться вместе с ошибкой")
	}
	assertSwarmVerdict(t, rep, true)
}

func TestRunTaskRepairJudgeInterruptedKeepsSwarmVerdict(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			cancel()
			return waitCanceled(ctx)
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, uxSpec(repoDir, "jv-int"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ожидали отмену контекста, получили %v", err)
	}
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED, получили %+v", rep)
	}
	assertSwarmVerdict(t, rep, true)
}

func TestRunTaskJudgeNonZeroExitIsUnavailable(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return executor.ExecResult{ExitCode: 1, ResultText: "network error"}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "jv-exit"))
	if err != nil {
		t.Fatalf("недоступность судьи — штатный исход без ошибки, получили %v", err)
	}
	if rep.Status != StatusJudgeUnavailable || !strings.Contains(rep.JudgeUnavailable, "exit code 1") {
		t.Fatalf("ожидали JUDGE_UNAVAILABLE с кодом выхода в причине: status=%s judge_unavailable=%q", rep.Status, rep.JudgeUnavailable)
	}
}

func TestRunTaskJudgeJSONWriteFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	const taskID = "jv-write"
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			// Каталог на месте judge.json: запись файла невозможна.
			if err := os.MkdirAll(filepath.Join(runDirOf(repoDir, taskID), "judge.json", "x"), 0o755); err != nil {
				t.Fatal(err)
			}
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if err == nil || !strings.Contains(err.Error(), "judge.json") || !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("сбой записи judge.json должен быть ErrSaveArtifacts с именем файла, получили %v", err)
	}
	assertReportHasJudge(t, rep)
}

func TestSelectTaskJudgeJSONWriteFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "jv-sel")
	if err := os.MkdirAll(filepath.Join(prev.RunDir, "judge.json", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "jv-sel"))
	if err == nil || !strings.Contains(err.Error(), "judge.json") || !errors.Is(err, ErrSaveArtifacts) {
		t.Fatalf("fibe select: сбой записи judge.json должен быть ErrSaveArtifacts с именем файла, получили %v", err)
	}
	assertReportHasJudge(t, rep)
}

func assertReportHasJudge(t *testing.T, rep *RunReport) {
	t.Helper()
	if rep == nil || rep.RunDir == "" {
		t.Fatalf("отчёт должен возвращаться вместе с ошибкой: %+v", rep)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(rep.RunDir, "report.json"))), &m); err != nil {
		t.Fatalf("report.json должен быть записан: %v", err)
	}
	if len(m["judge"]) == 0 || string(m["judge"]) == "null" {
		t.Fatalf("report.json должен содержать поле judge")
	}
}
