package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// runJudgeUnavailable выполняет fibe run, в котором оба кандидата зелёные, а судья упирается в лимит.
func runJudgeUnavailable(t *testing.T, repoDir, taskID string) *RunReport {
	t.Helper()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), uxSpec(repoDir, taskID))
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовительный RunTask: ожидали %s, получили %s", StatusJudgeUnavailable, rep.Status)
	}
	return rep
}

// selectExec — исполнитель для fibe select: считает вызовы судьи и любые локальные вызовы.
type selectExec struct {
	judgeCalls  int32
	localCalls  int32
	otherCalls  int32
	judgePrompt atomic.Value
	answer      func() executor.ExecResult
}

func (s *selectExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	switch {
	case isJudgeCall(req):
		atomic.AddInt32(&s.judgeCalls, 1)
		s.judgePrompt.Store(req.Prompt)
		return s.answer(), nil
	case isLocalCall(req):
		atomic.AddInt32(&s.localCalls, 1)
	default:
		atomic.AddInt32(&s.otherCalls, 1)
	}
	return executor.ExecResult{ExitCode: 0}, nil
}

func (s *selectExec) prompt() string {
	v, _ := s.judgePrompt.Load().(string)
	return v
}

func selectSpec(repoDir, taskID string) SelectSpec {
	return SelectSpec{
		RepoRoot:     repoDir,
		TaskID:       taskID,
		AgentTimeout: time.Minute,
		Config:       testConfig(),
	}
}

func TestSelectTaskAfterJudgeUnavailableBuildsBranch(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-ok")
	c1Before := readFile(t, filepath.Join(prev.RunDir, "c1.patch"))
	c2Before := readFile(t, filepath.Join(prev.RunDir, "c2.patch"))

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, "sel-ok")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview || rep.Branch != "fibe/sel-ok" || rep.WinnerIndex != 2 {
		t.Fatalf("неожиданный итог: status=%s branch=%s winner=%d", rep.Status, rep.Branch, rep.WinnerIndex)
	}
	if ex.judgeCalls != 1 || ex.localCalls != 0 || ex.otherCalls != 0 {
		t.Fatalf("fibe select вызывает только судью: judge=%d local=%d other=%d", ex.judgeCalls, ex.localCalls, ex.otherCalls)
	}
	if !strings.Contains(ex.prompt(), uxTaskPrompt) {
		t.Fatalf("без --spec судья должен получить текст задачи из task.md")
	}
	judge := false
	for _, ev := range rec.events {
		if ev.Kind == EventStageStart && ev.Stage == StageJudge {
			judge = ev.Paid && ev.Model == modelOf(spec.Config.Profiles["claude-sonnet"])
		}
	}
	if !judge {
		t.Error("начало шага judge не назвало модель платного судьи")
	}
	if rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("paid_calls должен вырасти на 1: было %d, стало %d", prev.PaidCalls, rep.PaidCalls)
	}
	if rep.JudgeUnavailable != "" {
		t.Fatalf("judge_unavailable должен очищаться после ответа судьи, получили %q", rep.JudgeUnavailable)
	}
	if rep.AuthorFamily != "qwen" {
		t.Fatalf("AuthorFamily победителя должен быть qwen, получили %q", rep.AuthorFamily)
	}

	if got := readFile(t, filepath.Join(rep.RunDir, "c1.patch")); got != c1Before {
		t.Fatalf("c1.patch изменён после fibe select")
	}
	if got := readFile(t, filepath.Join(rep.RunDir, "c2.patch")); got != c2Before {
		t.Fatalf("c2.patch изменён после fibe select")
	}
	if _, err := os.Stat(filepath.Join(rep.RunDir, "judge.json")); err != nil {
		t.Fatalf("judge.json не сохранён: %v", err)
	}
	m := readReportMap(t, rep.RunDir)
	if m["status"] != "READY_FOR_REVIEW" || m["branch"] != "fibe/sel-ok" {
		t.Fatalf("report.json не перезаписан: status=%v branch=%v", m["status"], m["branch"])
	}

	calc := gitShow(t, repoDir, "fibe/sel-ok:calc.go")
	if !strings.Contains(calc, "return a + b") || !strings.Contains(calc, "// Add складывает") {
		t.Fatalf("ветка должна содержать патч кандидата B (c2):\n%s", calc)
	}
	if test := gitShow(t, repoDir, "fibe/sel-ok:calc_test.go"); !strings.Contains(test, "TestAdd") {
		t.Fatalf("ветка должна содержать замороженный тест")
	}

	stages := rec.stages()
	if len(stages) != 2 || stages[0] != StageJudge || stages[1] != StageBranch {
		t.Fatalf("fibe select должен эмитить шаги [judge branch], получили %v", stages)
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusReadyForReview {
		t.Fatalf("последним должно быть task_done, получили %+v", last)
	}
}

func TestSelectTaskJudgeStillUnavailable(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-again")
	c1Before := readFile(t, filepath.Join(prev.RunDir, "c1.patch"))

	ex := &selectExec{answer: func() executor.ExecResult { return rateLimited("You've hit your weekly limit · resets Dec 8") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-again"))
	if err != nil {
		t.Fatalf("повторная недоступность судьи — штатный исход: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("ожидали %s, получили %s", StatusJudgeUnavailable, rep.Status)
	}
	if rep.PaidCalls != prev.PaidCalls+1 {
		t.Fatalf("отказ учитывается в paid_calls: было %d, стало %d", prev.PaidCalls, rep.PaidCalls)
	}
	if !strings.Contains(rep.JudgeUnavailable, "Dec 8") {
		t.Fatalf("judge_unavailable должен содержать новый текст отказа, получили %q", rep.JudgeUnavailable)
	}
	if rep.Branch != "" || branchExists(t, repoDir, "fibe/sel-again") {
		t.Fatalf("ветка не должна создаваться")
	}
	if got := readFile(t, filepath.Join(rep.RunDir, "c1.patch")); got != c1Before {
		t.Fatalf("c1.patch изменён")
	}
}

func TestSelectTaskAllIncomplete(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	runJudgeUnavailable(t, repoDir, "sel-inc")

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("all_incomplete", "") }}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-inc"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали NEEDS_HUMAN, получили %s", rep.Status)
	}
	if rep.Branch != "" || branchExists(t, repoDir, "fibe/sel-inc") {
		t.Fatalf("ветка не должна создаваться")
	}
	if ex.localCalls != 0 || ex.otherCalls != 0 || rep.Repair != nil || rep.Escalated {
		t.Fatalf("repair(1) и эскалация не запускаются в fibe select: local=%d other=%d", ex.localCalls, ex.otherCalls)
	}
}

func TestSelectTaskRejectsOtherStatus(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	okExec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "A"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	if _, err := NewEngine(okExec, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "sel-done")); err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-done"))
	if err == nil || !strings.Contains(err.Error(), "READY_FOR_REVIEW") {
		t.Fatalf("ожидали ошибку с фактическим статусом READY_FOR_REVIEW, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

func TestSelectTaskMissingData(t *testing.T) {
	t.Parallel()
	t.Run("нет каталога прогона", func(t *testing.T) {
		repoDir := initDemoRepo(t)
		ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
		_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "nope"))
		if err == nil || !strings.Contains(err.Error(), "report.json") {
			t.Fatalf("ожидали ошибку про report.json, получили %v", err)
		}
		if ex.judgeCalls != 0 {
			t.Fatalf("судья не должен вызываться")
		}
	})

	t.Run("нет frozen_sha", func(t *testing.T) {
		repoDir := initDemoRepo(t)
		prev := runJudgeUnavailable(t, repoDir, "sel-nofrozen")
		m := readReportMap(t, prev.RunDir)
		delete(m, "frozen_sha")
		writeReportMap(t, prev.RunDir, m)

		ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
		_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-nofrozen"))
		if err == nil || !strings.Contains(err.Error(), "frozen_sha") {
			t.Fatalf("ожидали ошибку про frozen_sha, получили %v", err)
		}
		if ex.judgeCalls != 0 {
			t.Fatalf("судья не должен вызываться")
		}
	})

	t.Run("нет зелёных кандидатов", func(t *testing.T) {
		repoDir := initDemoRepo(t)
		prev := runJudgeUnavailable(t, repoDir, "sel-nogreen")
		m := readReportMap(t, prev.RunDir)
		cands, _ := m["candidates"].([]any)
		for _, c := range cands {
			if cm, ok := c.(map[string]any); ok {
				cm["gate_passed"] = false
			}
		}
		writeReportMap(t, prev.RunDir, m)

		ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
		_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-nogreen"))
		if err == nil || !strings.Contains(err.Error(), "no green candidates") {
			t.Fatalf("ожидали ошибку про отсутствие зелёных кандидатов, получили %v", err)
		}
		if ex.judgeCalls != 0 {
			t.Fatalf("судья не должен вызываться")
		}
	})

	t.Run("нет task.md и нет --spec", func(t *testing.T) {
		repoDir := initDemoRepo(t)
		prev := runJudgeUnavailable(t, repoDir, "sel-notask")
		if err := os.Remove(filepath.Join(prev.RunDir, "task.md")); err != nil {
			t.Fatal(err)
		}
		ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
		_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-notask"))
		if err == nil {
			t.Fatalf("без task.md и --spec ожидали ошибку")
		}
		if ex.judgeCalls != 0 {
			t.Fatalf("судья не должен вызываться")
		}
	})
}

func TestSelectTaskBranchAlreadyExists(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	runJudgeUnavailable(t, repoDir, "sel-branch")
	cmd := exec.Command("git", "branch", "fibe/sel-branch")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git branch: %v\n%s", err, out)
	}

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	if _, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-branch")); err == nil {
		t.Fatalf("при существующей ветке ожидали ошибку")
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

func TestSelectTaskBudgetExhausted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "sel-budget")
	m := readReportMap(t, prev.RunDir)
	m["paid_calls"] = m["max_paid_calls"]
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sel-budget"))
	if err == nil || !strings.Contains(err.Error(), "paid call budget") {
		t.Fatalf("ожидали ошибку о бюджете платных вызовов, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

func TestSelectTaskCrossFamilyViolation(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	runJudgeUnavailable(t, repoDir, "sel-family")

	cfg := testConfig()
	paid := cfg.Profiles["claude-sonnet"]
	paid.Family = "qwen" // судья того же семейства, что авторы патчей
	cfg.Profiles["claude-sonnet"] = paid

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	spec := selectSpec(repoDir, "sel-family")
	spec.Config = cfg
	if _, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec); err == nil || !strings.Contains(err.Error(), "Cross-Family") {
		t.Fatalf("ожидали ошибку нарушения Cross-Family, получили %v", err)
	}
	if ex.judgeCalls != 0 {
		t.Fatalf("судья не должен вызываться")
	}
}

func TestSelectTaskSpecOverridesTaskMd(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	runJudgeUnavailable(t, repoDir, "sel-spec")

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	spec := selectSpec(repoDir, "sel-spec")
	spec.TaskPrompt = "ОСОБЫЙ ТЕКСТ ЗАДАЧИ ИЗ --spec"
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if !strings.Contains(ex.prompt(), "ОСОБЫЙ ТЕКСТ ЗАДАЧИ ИЗ --spec") {
		t.Fatalf("судья должен получить текст из --spec")
	}
	if strings.Contains(ex.prompt(), uxTaskPrompt) {
		t.Fatalf("--spec должен заменять task.md, а не дополнять")
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s", rep.Status)
	}
}
