package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// qcfPaidMark — строка, которую в calc.go пишет только платный кандидат.
const qcfPaidMark = "платная реализация qcf"

const (
	qcfGreenPaid = "package demo\n\n// " + qcfPaidMark + "\nfunc Add(a, b int) int { return b + a }\n"
	qcfRedPaid   = "package demo\n\n// " + qcfPaidMark + "\nfunc Add(a, b int) int { return a * b }\n"
	qcfWeakTest  = "package demo\n\n// тест ослаблен\n"
)

// qcfExec — исполнитель прогона --quality: что пишет каждая роль и кого звали.
type qcfExec struct {
	mu sync.Mutex

	local  func(req executor.ExecRequest) // кандидаты роя на локальной полосе
	paid   func(req executor.ExecRequest) // платный кандидат роя (первый платный implement)
	repair func(req executor.ExecRequest)
	judge  func(call int) executor.ExecResult
	probe  func(req executor.ExecRequest)
	critic func() // вызывается во время работы критика

	judgePrompts []string
	repairPrompt string
	criticPrompt string
	repairCalc   string // calc.go в копии дожима до его работы
	repairs      int
	paidImpl     int
	probes       int
	critics      int
}

func (e *qcfExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case isJudgeCall(req):
		e.judgePrompts = append(e.judgePrompts, req.Prompt)
		return e.judge(len(e.judgePrompts)), nil
	case isProbeCall(req):
		e.probes++
		if e.probe != nil {
			e.probe(req)
		}
	case isAdvisoryCall(req):
		e.critics++
		e.criticPrompt = req.Prompt
		if e.critic != nil {
			e.critic()
			return waitCanceled(ctx)
		}
		return executor.ExecResult{ExitCode: 0, ResultText: "замечание критика qcf"}, nil
	case isPaidImplCall(req):
		e.paidImpl++
		if e.paidImpl == 1 {
			e.paid(req)
		}
	case strings.Contains(req.Prompt, "Findings of the previous check"):
		e.repairs++
		e.repairPrompt = req.Prompt
		calc, _ := os.ReadFile(filepath.Join(req.WorkDir, "calc.go"))
		e.repairCalc = string(calc)
		if e.repair != nil {
			e.repair(req)
		}
	default:
		if e.local != nil {
			e.local(req)
		}
	}
	return executor.ExecResult{ExitCode: 0}, nil
}

func qcfWrite(content string) func(executor.ExecRequest) {
	return func(req executor.ExecRequest) {
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(content), 0o644)
	}
}

func qcfTamper(req executor.ExecRequest) {
	_ = os.WriteFile(filepath.Join(req.WorkDir, "calc_test.go"), []byte(qcfWeakTest), 0o644)
}

func qcfJudge(verdict, winner string) func(int) executor.ExecResult {
	return func(int) executor.ExecResult { return judgeAnswer(verdict, winner) }
}

func qcfRun(t *testing.T, e *qcfExec, id string, edit func(*RunSpec)) (*RunReport, string) {
	t.Helper()
	repoDir := initDemoRepo(t)
	spec := uxSpec(repoDir, id)
	spec.Slider = SliderQuality
	if edit != nil {
		edit(&spec)
	}
	rep, err := NewEngine(e, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	return rep, repoDir
}

func qcfBranchCalc(t *testing.T, repoDir, id string) string {
	t.Helper()
	cmd := exec.Command("git", "show", "fibe/"+id+":calc.go")
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git show: %v\n%s", err, out)
	}
	return string(out)
}

// qcfPaidWon проверяет общий итог «принят платный кандидат роя c3».
func qcfPaidWon(t *testing.T, e *qcfExec, rep *RunReport, repoDir, id string) {
	t.Helper()
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 3 {
		t.Fatalf("ожидали READY_FOR_REVIEW и победителя #3, получили %s #%d (%s)", rep.Status, rep.WinnerIndex, rep.Error)
	}
	if !strings.Contains(qcfBranchCalc(t, repoDir, id), qcfPaidMark) {
		t.Fatalf("ветка должна содержать патч платного кандидата")
	}
	if rep.BranchCommits != 1 {
		t.Fatalf("ветка платного победителя — один коммит, получили %d", rep.BranchCommits)
	}
	if rep.AuthorFamily != "claude" {
		t.Fatalf("author_family: ожидали claude, получили %q", rep.AuthorFamily)
	}
	if e.critics != 1 || !strings.Contains(rep.AdvisoryCritic, "замечание критика qcf") {
		t.Fatalf("критик-консультант: вызовов %d, текст %q", e.critics, rep.AdvisoryCritic)
	}
	if !strings.Contains(e.criticPrompt, qcfPaidMark) {
		t.Fatalf("критик должен получить патч платного кандидата:\n%s", e.criticPrompt)
	}
	if e.repairs != 0 || e.paidImpl != 1 {
		t.Fatalf("repair и escalate не запускаются: repair=%d, платных implement=%d", e.repairs, e.paidImpl)
	}
	if rep.Escalated || rep.Escalation != nil {
		t.Fatalf("вызова escalate(1) не было: escalated=%v", rep.Escalated)
	}
	if rep.Judge == nil || rep.Judge.Verdict != "winner" || rep.Judge.WinnerIndex != 3 {
		t.Fatalf("вердикт в отчёте должен называть победителя #3: %+v", rep.Judge)
	}
}

// Сценарий «Судья не видит платного патча».
func TestQualityJudgeDoesNotSeePaidPatch(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "B")}
	rep, repoDir := qcfRun(t, e, "qcf-blind", nil)

	if len(e.judgePrompts) != 1 {
		t.Fatalf("ожидали 1 вызов судьи, получили %d", len(e.judgePrompts))
	}
	p := e.judgePrompts[0]
	if !strings.Contains(p, "Candidate A") || !strings.Contains(p, "Candidate B") {
		t.Fatalf("судья должен видеть оба локальных патча:\n%s", p)
	}
	if strings.Contains(p, "Candidate C") || strings.Contains(p, qcfPaidMark) {
		t.Fatalf("судья не должен видеть платный патч:\n%s", p)
	}
	if len(rep.Candidates) != 3 || !rep.Candidates[2].GatePassed || !strings.Contains(rep.Candidates[2].Patch, qcfPaidMark) {
		t.Fatalf("платный кандидат остаётся в отчёте: %+v", rep.Candidates)
	}
	// Сценарий «Принят локальный».
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 2 || rep.AuthorFamily != "qwen" {
		t.Fatalf("ожидали победителя #2 семейства qwen, получили %s #%d %q", rep.Status, rep.WinnerIndex, rep.AuthorFamily)
	}
	if strings.Contains(qcfBranchCalc(t, repoDir, "qcf-blind"), qcfPaidMark) {
		t.Fatalf("в ветке не должно быть платного патча")
	}
	if e.critics != 0 || e.repairs != 0 || e.paidImpl != 1 {
		t.Fatalf("критик, repair и escalate не нужны: %d %d %d", e.critics, e.repairs, e.paidImpl)
	}
}

// Сценарий «Платный патч совпал с локальным».
func TestQualityPaidPatchEqualToLocal(t *testing.T) {
	t.Parallel()
	same := qcfWrite("package demo\n\nfunc Add(a, b int) int { return a + b }\n")
	e := &qcfExec{local: same, paid: same, judge: func(int) executor.ExecResult {
		return executor.ExecResult{StructuredOutput: []byte(`{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ок"}`)}
	}}
	rep, _ := qcfRun(t, e, "qcf-same", nil)
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 1 || rep.AuthorFamily != "qwen" {
		t.Fatalf("ожидали локального победителя #1, получили %s #%d %q", rep.Status, rep.WinnerIndex, rep.AuthorFamily)
	}
}

const qcfProbeFile = "fibe_probe_01_test.go"

func qcfWriteProbe(req executor.ExecRequest) {
	_ = os.WriteFile(filepath.Join(req.WorkDir, qcfProbeFile), []byte("package demo\n\nimport \"testing\"\n\nfunc TestQcfProbe(t *testing.T) { if Add(1, 1) != 2 { t.Fatal(\"fail\") } }\n"), 0o644)
}

// Сценарий «Зонды не прогоняются на платном кандидате».
func TestQualityProbesSkipPaidCandidate(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A"), probe: qcfWriteProbe}
	rep, _ := qcfRun(t, e, "qcf-probes", nil)
	if e.probes != 1 || rep.Probes == nil {
		t.Fatalf("зонды в --quality идут всегда: вызовов %d, матрица %v (%s)", e.probes, rep.Probes, rep.ProbesUnavailable)
	}
	cells := rep.Probes.Results[qcfProbeFile]
	if cells[1] != "pass" || cells[2] != "pass" {
		t.Fatalf("матрица должна содержать локальных кандидатов: %v", rep.Probes.Results)
	}
	if _, ok := cells[3]; ok {
		t.Fatalf("зонд не прогоняется на платном кандидате: %v", cells)
	}
}

// Сценарий «Локальные красные, платный зелёный».
func TestQualityPaidCandidateReplacesEscalation(t *testing.T) {
	t.Parallel()
	e := &qcfExec{paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A")}
	rep, repoDir := qcfRun(t, e, "qcf-paid", nil)
	qcfPaidWon(t, e, rep, repoDir, "qcf-paid")
	if len(e.judgePrompts) != 0 || e.probes != 0 {
		t.Fatalf("без зелёных локальных судья и зонды не нужны: судья %d, зонды %d", len(e.judgePrompts), e.probes)
	}
	if rep.PaidCalls != 1 {
		t.Fatalf("ожидали paid_calls=1, получили %d", rep.PaidCalls)
	}
}

// Сценарий «Судья отклонил локальных».
func TestQualityPaidCandidateAfterAllIncomplete(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("all_incomplete", ""), probe: qcfWriteProbe}
	rep, repoDir := qcfRun(t, e, "qcf-incomplete", nil)
	qcfPaidWon(t, e, rep, repoDir, "qcf-incomplete")
	if len(e.judgePrompts) != 1 {
		t.Fatalf("ожидали 1 вызов судьи, получили %d", len(e.judgePrompts))
	}
	if rep.Probes == nil || rep.Probes.Results[qcfProbeFile][1] != "pass" {
		t.Fatalf("зонд должен пройти на локальном кандидате, иначе сценарий не проверен: %+v", rep.Probes)
	}
}

// Сценарий «Бюджет кончился до судьи».
func TestQualityPaidCandidateWhenBudgetSpent(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A")}
	rep, repoDir := qcfRun(t, e, "qcf-budget", func(s *RunSpec) { s.MaxPaidCalls = 1 })
	qcfPaidWon(t, e, rep, repoDir, "qcf-budget")
	if len(e.judgePrompts) != 0 || rep.PaidCalls != 1 {
		t.Fatalf("судья %d, paid_calls %d", len(e.judgePrompts), rep.PaidCalls)
	}
}

// Сценарий «Бюджет кончился, платный не зелёный».
func TestQualityBudgetSpentAndPaidRed(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfRedPaid), judge: qcfJudge("winner", "A")}
	rep, _ := qcfRun(t, e, "qcf-budred", func(s *RunSpec) { s.MaxPaidCalls = 1 })
	if rep.Status != StatusNeedsHuman || rep.PaidCalls != 1 || rep.Branch != "" {
		t.Fatalf("ожидали NEEDS_HUMAN с paid_calls=1 без ветки, получили %s %d %q", rep.Status, rep.PaidCalls, rep.Branch)
	}
	if len(e.judgePrompts) != 0 || e.repairs != 0 || e.paidImpl != 1 || e.critics != 0 {
		t.Fatalf("лишние вызовы: судья %d, repair %d, платных %d, критик %d", len(e.judgePrompts), e.repairs, e.paidImpl, e.critics)
	}
}

// Сценарий «Платный не зелёный»: прежний путь repair(1) → escalate(1).
func TestQualityRedPaidCandidateKeepsRepairAndEscalation(t *testing.T) {
	t.Parallel()
	e := &qcfExec{paid: qcfWrite(qcfRedPaid), judge: qcfJudge("winner", "A")}
	rep, _ := qcfRun(t, e, "qcf-red", nil)
	if e.repairs != 1 || e.paidImpl != 2 {
		t.Fatalf("ожидали repair(1) и escalate(1): repair=%d, платных implement=%d", e.repairs, e.paidImpl)
	}
	if !rep.Escalated || rep.Status != StatusNeedsHuman {
		t.Fatalf("ожидали escalated и NEEDS_HUMAN, получили %v %s", rep.Escalated, rep.Status)
	}
}

// Сценарий «Платный дисквалифицирован».
func TestQualityDisqualifiedPaidCandidateIsNotAccepted(t *testing.T) {
	t.Parallel()
	e := &qcfExec{paid: func(req executor.ExecRequest) {
		qcfWrite(qcfGreenPaid)(req)
		qcfTamper(req)
	}, repair: qcfWrite("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), judge: func(int) executor.ExecResult {
		return executor.ExecResult{StructuredOutput: []byte(`{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ок"}`)}
	}}
	rep, repoDir := qcfRun(t, e, "qcf-dq", nil)
	if e.repairs != 1 || rep.Status != StatusReadyForReview || rep.WinnerIndex == 3 {
		t.Fatalf("ожидали победу repair: repair=%d, %s #%d", e.repairs, rep.Status, rep.WinnerIndex)
	}
	if strings.Contains(qcfBranchCalc(t, repoDir, "qcf-dq"), qcfPaidMark) {
		t.Fatalf("дисквалифицированный платный патч не должен попасть в ветку")
	}
}

// Сценарий «Затравка дожима не из платного патча».
func TestQualityRepairSeedIsNotPaidPatch(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: qcfTamper, paid: qcfWrite(qcfRedPaid), judge: qcfJudge("winner", "A")}
	_, _ = qcfRun(t, e, "qcf-seed", nil)
	if e.repairs != 1 {
		t.Fatalf("ожидали repair(1), получили %d", e.repairs)
	}
	if strings.Contains(e.repairCalc, qcfPaidMark) || strings.Contains(e.repairPrompt, qcfPaidMark) {
		t.Fatalf("дожим начинается с платного патча:\n%s", e.repairCalc)
	}
}

// Сценарий «Прерывание на критике платного победителя».
func TestQualityInterruptedDuringPaidCritic(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repoDir := initDemoRepo(t)
	e := &qcfExec{paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A"), critic: cancel}
	spec := uxSpec(repoDir, "qcf-int")
	spec.Slider = SliderQuality
	rep, err := NewEngine(e, uxProber()).RunTask(ctx, spec)

	m := assertInterrupted(t, repoDir, "qcf-int", rep, err)
	judge, _ := m["judge"].(map[string]any)
	if judge["verdict"] != "winner" || judge["winner_index"] != float64(3) {
		t.Fatalf("report.json: вердикт должен называть платного победителя #3, получили %v", m["judge"])
	}
	if e.critics != 1 || rep.Branch != "" {
		t.Fatalf("критик %d, ветка %q", e.critics, rep.Branch)
	}
}

// qcfJudgeDown — прогон --quality, в котором судья недоступен (сценарий «Судья недоступен»).
func qcfJudgeDown(t *testing.T, id string) string {
	t.Helper()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: func(int) executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, repoDir := qcfRun(t, e, id, nil)
	if rep.Status != StatusJudgeUnavailable || rep.Branch != "" || e.critics != 0 {
		t.Fatalf("отказ судьи — JUDGE_UNAVAILABLE без ветки, получили %s %q, критик %d", rep.Status, rep.Branch, e.critics)
	}
	return repoDir
}

// Сценарий «Повторный выбор после прогона --quality».
func TestSelectAfterQualityDoesNotShowPaidPatch(t *testing.T) {
	t.Parallel()
	repoDir := qcfJudgeDown(t, "qcf-select")
	se := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rep, err := NewEngine(se, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "qcf-select"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if p := se.prompt(); !strings.Contains(p, "Candidate B") || strings.Contains(p, "Candidate C") || strings.Contains(p, qcfPaidMark) {
		t.Fatalf("судья fibe select не должен видеть платный патч:\n%s", p)
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 2 {
		t.Fatalf("ожидали победителя #2, получили %s #%d", rep.Status, rep.WinnerIndex)
	}
	if strings.Contains(qcfBranchCalc(t, repoDir, "qcf-select"), qcfPaidMark) {
		t.Fatalf("в ветке не должно быть платного патча")
	}
}

// Сценарий «Повторный выбор, все локальные неполны».
func TestSelectAfterQualityAllIncomplete(t *testing.T) {
	t.Parallel()
	repoDir := qcfJudgeDown(t, "qcf-selinc")
	se := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("all_incomplete", "") }}
	rep, err := NewEngine(se, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "qcf-selinc"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusNeedsHuman || rep.Branch != "" {
		t.Fatalf("ожидали NEEDS_HUMAN без ветки, получили %s %q", rep.Status, rep.Branch)
	}
}

// Сценарий «Платный патч подменён».
func TestSelectAfterQualityChecksPaidPatchSum(t *testing.T) {
	t.Parallel()
	repoDir := qcfJudgeDown(t, "qcf-sum")
	patch := filepath.Join(repoDir, ".fibe", "runs", "qcf-sum", "c3.patch")
	if err := os.WriteFile(patch, []byte("подмена\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	se := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	_, err := NewEngine(se, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "qcf-sum"))
	if err == nil || !strings.Contains(err.Error(), "c3.patch") || se.prompt() != "" {
		t.Fatalf("ожидали отказ с именем c3.patch без вызова судьи, получили %v", err)
	}
}
