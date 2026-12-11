package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
	"github.com/openfibe/openfibe/internal/core/store"
)

// add-plan-and-do: fibe plan и fibe do (design §2–§4).

const plRequest = "починить Add"

func plPlan() planner.Plan {
	return planner.Plan{
		Class:     "bugfix",
		Workflow:  "best_of_n",
		GateMode:  "red_green",
		Pkgs:      []string{"./"},
		Task:      "ЗАДАЧА-ПЛАНА: функция Add должна складывать",
		Rationale: "дефект в calc.go",
	}
}

func plAnswer(p planner.Plan) executor.ExecResult {
	raw, _ := json.Marshal(p)
	return executor.ExecResult{StructuredOutput: raw}
}

func plInvalid() executor.ExecResult {
	p := plPlan()
	p.Class = "docs"
	return plAnswer(p)
}

// plRepo — демо-репозиторий, где красный тест закоммичен: база RED без --frozen-tests.
func plRepo(t *testing.T) string {
	t.Helper()
	dir := initDemoRepo(t)
	for _, args := range [][]string{{"add", "calc_test.go"}, {"commit", "-qm", "красный тест"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

func plHead(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// plExec — исполнитель: запросы планировщика (по JSON-схеме плана) отвечают по очереди
// answers, судья — judge(), локальные кандидаты пишут исправление.
type plExec struct {
	mu        sync.Mutex
	answers   []func(ctx context.Context) (executor.ExecResult, error)
	planReqs  []executor.ExecRequest
	judge     func() executor.ExecResult
	local     int32
	judgeCall int32
}

func (p *plExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.JSONSchema == planner.JSONSchema {
		p.mu.Lock()
		i := len(p.planReqs)
		p.planReqs = append(p.planReqs, req)
		p.mu.Unlock()
		if i >= len(p.answers) {
			return executor.ExecResult{}, errors.New("тест: лишний вызов планировщика")
		}
		return p.answers[i](ctx)
	}
	if isJudgeCall(req) {
		atomic.AddInt32(&p.judgeCall, 1)
		if p.judge != nil {
			return p.judge(), nil
		}
		return judgeAnswer("winner", "B"), nil
	}
	if isLocalCall(req) {
		atomic.AddInt32(&p.local, 1)
	}
	writeFix(req)
	return executor.ExecResult{ExitCode: 0}, nil
}

func (p *plExec) planCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.planReqs)
}

func answers(rs ...executor.ExecResult) []func(context.Context) (executor.ExecResult, error) {
	var out []func(context.Context) (executor.ExecResult, error)
	for _, r := range rs {
		r := r
		out = append(out, func(context.Context) (executor.ExecResult, error) { return r, nil })
	}
	return out
}

func plSpec(repoDir, id string) PlanSpec {
	return PlanSpec{
		TaskID:       id,
		RepoRoot:     repoDir,
		Request:      plRequest,
		Slider:       SliderBalanced,
		AgentTimeout: time.Minute,
		Config:       testConfig(),
	}
}

func plDoSpec(repoDir, id string) DoSpec {
	return DoSpec{PlanSpec: plSpec(repoDir, id), GateTimeout: 30 * time.Second}
}

func plFile(repoDir, id string) string {
	return filepath.Join(repoDir, ".fibe", "plans", id+".json")
}

func plAssertNoFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("файл %s не должен существовать (stat: %v)", path, err)
	}
}

// --- fibe plan ---

func TestPlanTaskSavesPlanAndCallsPlannerOnce(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	saved, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p1"))
	if err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	if ex.planCalls() != 1 || saved.PaidCalls != 1 || ex.local != 0 {
		t.Fatalf("ожидали один вызов планировщика и ни одного локального: plan=%d paid=%d local=%d", ex.planCalls(), saved.PaidCalls, ex.local)
	}
	req := ex.planReqs[0]
	if req.Mode != executor.ModeReadOnly || req.Profile.Lane != "paid" || req.JSONSchema == "" {
		t.Fatalf("запрос планировщика: mode=%s lane=%s schema=%q", req.Mode, req.Profile.Lane, req.JSONSchema)
	}
	if wd := req.WorkDir; wd == "" || wd == repoDir || wd == jRepoKey(t, repoDir) {
		t.Fatalf("планировщик должен работать в отдельном рабочем дереве, а не в корне: %q", req.WorkDir)
	}
	for _, want := range []string{plRequest, "qwen/qwen4-35b-a3b", "optimal_jobs=2", "best_of_n", "No history with sufficient data."} {
		if !strings.Contains(req.Prompt, want) {
			t.Fatalf("промпт планировщика должен содержать %q:\n%s", want, req.Prompt)
		}
	}

	raw, err := os.ReadFile(plFile(repoDir, "p1"))
	if err != nil {
		t.Fatalf("файл плана: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["task_id"] != "p1" || m["slider"] != "balanced" || m["paid_calls"].(float64) != 1 || m["class"] != "bugfix" ||
		m["request"] != plRequest || m["base_sha"] != plHead(t, repoDir) {
		t.Fatalf("файл плана: %s", raw)
	}
	if saved.TaskID != "p1" || saved.BaseSHA != plHead(t, repoDir) || saved.Task != plPlan().Task {
		t.Fatalf("возвращённый план: %+v", saved)
	}
}

func TestPlanTaskRetriesWithValidatorErrors(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plAnswer(plPlan()))}
	saved, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p-retry"))
	if err != nil || saved.PaidCalls != 2 || ex.planCalls() != 2 {
		t.Fatalf("исправление со второй попытки: saved=%+v err=%v calls=%d", saved, err, ex.planCalls())
	}
	second := ex.planReqs[1].Prompt
	if !strings.Contains(second, "rejected by the validator") || !strings.Contains(second, "class") || !strings.Contains(second, "docs") {
		t.Fatalf("второй промпт должен содержать ошибку о class:\n%s", second)
	}
}

func TestPlanTaskGivesUpAfterThreeInvalid(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plInvalid(), plInvalid())}
	saved, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p-bad"))
	if !errors.Is(err, ErrPlanFailed) || saved != nil {
		t.Fatalf("три невалидных ответа — ErrPlanFailed без плана, получили saved=%v err=%v", saved, err)
	}
	if ex.planCalls() != 3 || ex.local != 0 || !strings.Contains(err.Error(), "3") || !strings.Contains(err.Error(), "class") {
		t.Fatalf("calls=%d local=%d err=%v", ex.planCalls(), ex.local, err)
	}
	plAssertNoFile(t, plFile(repoDir, "p-bad"))
}

func TestPlanTaskCheapHasNoRetry(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plAnswer(plPlan()))}
	spec := plSpec(repoDir, "p-cheap")
	spec.Slider = SliderCheap
	_, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), spec)
	if !errors.Is(err, ErrPlanFailed) || ex.planCalls() != 1 {
		t.Fatalf("в --cheap одна попытка: calls=%d err=%v", ex.planCalls(), err)
	}
}

func TestPlanTaskAgentRefusalIsNotRetried(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(rateLimited(rateLimitText), plAnswer(plPlan()))}
	_, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p-limit"))
	if !errors.Is(err, ErrPlanFailed) || ex.planCalls() != 1 || !strings.Contains(err.Error(), "1") {
		t.Fatalf("отказ агента не повторяется: calls=%d err=%v", ex.planCalls(), err)
	}
	plAssertNoFile(t, plFile(repoDir, "p-limit"))
}

func TestPlanTaskInterrupted(t *testing.T) {
	repoDir := plRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &plExec{answers: []func(context.Context) (executor.ExecResult, error){
		func(c context.Context) (executor.ExecResult, error) {
			cancel()
			<-c.Done()
			return executor.ExecResult{}, c.Err()
		},
	}}
	saved, err := NewEngine(ex, uxProber()).PlanTask(ctx, plSpec(repoDir, "p-int"))
	if !errors.Is(err, context.Canceled) || saved != nil || !strings.Contains(err.Error(), "1") {
		t.Fatalf("прерывание планировщика: saved=%v err=%v", saved, err)
	}
	if ex.planCalls() != 1 || ex.local != 0 {
		t.Fatalf("после прерывания не должно быть вызовов: plan=%d local=%d", ex.planCalls(), ex.local)
	}
	plAssertNoFile(t, plFile(repoDir, "p-int"))
}

func TestPlanTaskHistoryOnlyReliableCells(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	spec := plSpec(repoDir, "p-hist")
	spec.History = []store.Cell{
		{Class: "bugfix", Workflow: "best_of_n", LocalModel: "model-RELIABLE", N: 11, Reliable: true, Statuses: map[string]int{}},
		{Class: "feature", Workflow: "best_of_n", LocalModel: "model-THIN", N: 2, Statuses: map[string]int{}},
	}
	if _, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), spec); err != nil {
		t.Fatalf("PlanTask: %v", err)
	}
	p := ex.planReqs[0].Prompt
	if !strings.Contains(p, "model-RELIABLE") || strings.Contains(p, "model-THIN") {
		t.Fatalf("в промпт идут только достаточные ячейки:\n%s", p)
	}
}

func TestPlanTaskWriteFailureReturnsPlan(t *testing.T) {
	repoDir := plRepo(t)
	if err := os.MkdirAll(filepath.Join(repoDir, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, ".fibe", "plans"), []byte("файл"), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	saved, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p-wfail"))
	if err == nil || saved == nil || saved.Class != "bugfix" {
		t.Fatalf("сбой записи файла плана — ошибка вместе с планом: saved=%v err=%v", saved, err)
	}
}

func TestPlanTaskOverwritesExistingFile(t *testing.T) {
	repoDir := plRepo(t)
	second := plPlan()
	second.Rationale = "ВТОРОЙ-ПЛАН"
	for _, p := range []planner.Plan{plPlan(), second} {
		ex := &plExec{answers: answers(plAnswer(p))}
		if _, err := NewEngine(ex, uxProber()).PlanTask(context.Background(), plSpec(repoDir, "p-twice")); err != nil {
			t.Fatalf("PlanTask: %v", err)
		}
	}
	if raw := readFile(t, plFile(repoDir, "p-twice")); !strings.Contains(raw, "ВТОРОЙ-ПЛАН") {
		t.Fatalf("файл плана должен перезаписываться:\n%s", raw)
	}
}

// --- fibe do ---

func TestDoTaskEndToEnd(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	rj := &recJournal{}
	rec := &eventRecorder{}
	spec := plDoSpec(repoDir, "d1")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).WithJournal(rj).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.Status != StatusReadyForReview || !branchExists(t, repoDir, "fibe/d1") {
		t.Fatalf("ожидали READY_FOR_REVIEW с веткой fibe/d1, получили %s", rep.Status)
	}
	if rep.GateCmd != "go build ./... && go vet ./ && go test -count=1 ./" {
		t.Fatalf("гейт прогона = %q", rep.GateCmd)
	}
	if rep.MaxPaidCalls != 4 || rep.PaidCalls != 1 || rep.PlanPaidCalls != 1 || rep.EntryMode != "do" || rep.TaskClass != "bugfix" {
		t.Fatalf("отчёт: max=%d paid=%d plan=%d mode=%q class=%q", rep.MaxPaidCalls, rep.PaidCalls, rep.PlanPaidCalls, rep.EntryMode, rep.TaskClass)
	}
	task := readFile(t, filepath.Join(rep.RunDir, "task.md"))
	if !strings.Contains(task, plPlan().Task) || !strings.Contains(task, plRequest) {
		t.Fatalf("текст задачи роя должен содержать task плана и исходный текст:\n%s", task)
	}
	m := readReportMap(t, rep.RunDir)
	if m["entry_mode"] != "do" || m["plan_paid_calls"].(float64) != 1 {
		t.Fatalf("report.json: entry_mode=%v plan_paid_calls=%v", m["entry_mode"], m["plan_paid_calls"])
	}
	var pj map[string]any
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(rep.RunDir, "plan.json"))), &pj); err != nil || pj["class"] != "bugfix" || pj["task_id"] != "d1" {
		t.Fatalf("plan.json в каталоге прогона: %v %v", pj, err)
	}
	plAssertNoFile(t, plFile(repoDir, "d1"))
	if rj.calls() != 1 || rj.entries[0].EntryMode != "do" || rj.entries[0].PaidCalls != 2 {
		t.Fatalf("строка журнала fibe do: %+v", rj.entries)
	}
	if st := rec.stages(); len(st) == 0 || st[0] != StagePlan || rec.stageIndex(t, StagePlan) > rec.stageIndex(t, StagePreflight) {
		t.Fatalf("шаг plan должен идти первым, до preflight: %v", st)
	}
}

func TestDoTaskBudgetAfterRetry(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plAnswer(plPlan()))}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), plDoSpec(repoDir, "d-budget"))
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.MaxPaidCalls != 3 || rep.PlanPaidCalls != 2 {
		t.Fatalf("остаток бюджета прогону: max=%d plan=%d, ожидали 3 и 2", rep.MaxPaidCalls, rep.PlanPaidCalls)
	}
	if m := readReportMap(t, rep.RunDir); m["max_paid_calls"].(float64) != 3 {
		t.Fatalf("report.json: max_paid_calls=%v", m["max_paid_calls"])
	}
}

func TestDoTaskCheapRunHasNoPaidBudget(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	spec := plDoSpec(repoDir, "d-cheap")
	spec.Slider = SliderCheap
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.MaxPaidCalls != 0 || rep.PlanPaidCalls != 1 || rep.PaidCalls != 0 || ex.judgeCall != 0 {
		t.Fatalf("--cheap: max=%d plan=%d paid=%d judge=%d", rep.MaxPaidCalls, rep.PlanPaidCalls, rep.PaidCalls, ex.judgeCall)
	}
}

func TestDoTaskSavedPlanSkipsPlanner(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{}
	spec := plDoSpec(repoDir, "")
	spec.Request = ""
	spec.Slider = ""
	spec.Plan = &planner.Saved{Plan: plPlan(), TaskID: "d-saved", Slider: "balanced", PaidCalls: 2, Request: plRequest}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask --plan: %v", err)
	}
	if ex.planCalls() != 0 || rep.PlanPaidCalls != 0 || rep.TaskID != "d-saved" || rep.MaxPaidCalls != 5 {
		t.Fatalf("сохранённый план: plan=%d planPaid=%d id=%q max=%d", ex.planCalls(), rep.PlanPaidCalls, rep.TaskID, rep.MaxPaidCalls)
	}
	if task := readFile(t, filepath.Join(rep.RunDir, "task.md")); !strings.Contains(task, plPlan().Task) || !strings.Contains(task, plRequest) {
		t.Fatalf("task.md:\n%s", task)
	}
}

func TestDoTaskSavedPlanSliderFlagWins(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{}
	spec := plDoSpec(repoDir, "d-slider")
	spec.Request = ""
	spec.Slider = SliderCheap
	spec.Plan = &planner.Saved{Plan: plPlan(), TaskID: "d-slider", Slider: "quality"}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.Slider != SliderCheap || rep.MaxPaidCalls != 0 {
		t.Fatalf("ползунок из спецификации важнее файла: slider=%s max=%d", rep.Slider, rep.MaxPaidCalls)
	}
}

func TestDoTaskInvalidSavedPlan(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{}
	bad := plPlan()
	bad.Pkgs = []string{"./nodir"}
	spec := plDoSpec(repoDir, "d-badplan")
	spec.Plan = &planner.Saved{Plan: bad}
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if !errors.Is(err, ErrPlanFailed) || rep != nil || ex.local != 0 || !strings.Contains(err.Error(), "./nodir") {
		t.Fatalf("невалидный сохранённый план: rep=%v err=%v local=%d", rep, err, ex.local)
	}
}

func TestDoTaskPlanFailureStartsNoRun(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plInvalid(), plInvalid(), plInvalid())}
	rj := &recJournal{}
	rep, err := NewEngine(ex, uxProber()).WithJournal(rj).DoTask(context.Background(), plDoSpec(repoDir, "d-fail"))
	if !errors.Is(err, ErrPlanFailed) || rep != nil || ex.local != 0 || rj.calls() != 0 {
		t.Fatalf("отказ планировщика: rep=%v err=%v local=%d journal=%d", rep, err, ex.local, rj.calls())
	}
	if _, sErr := os.Stat(filepath.Join(repoDir, ".fibe", "runs", "d-fail")); !errors.Is(sErr, os.ErrNotExist) {
		t.Fatalf("каталог прогона не должен создаваться (stat: %v)", sErr)
	}
}

func TestRunTaskReportHasNoDoFields(t *testing.T) {
	repoDir := initDemoRepo(t)
	rj := &recJournal{}
	rep, err := NewEngine(winnerExec(), uxProber()).WithJournal(rj).RunTask(context.Background(), uxSpec(repoDir, "r-nodo"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	m := readReportMap(t, rep.RunDir)
	for _, k := range []string{"entry_mode", "plan_paid_calls"} {
		if _, ok := m[k]; ok {
			t.Fatalf("report.json fibe run не должен содержать %s", k)
		}
	}
	if _, err := os.Stat(filepath.Join(rep.RunDir, "plan.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("у fibe run нет plan.json")
	}
	if rj.entries[0].EntryMode != "run" || rj.entries[0].PaidCalls != rep.PaidCalls {
		t.Fatalf("строка журнала fibe run: %+v", rj.entries[0])
	}
}

func TestSelectAfterDoKeepsPlanCalls(t *testing.T) {
	repoDir := plRepo(t)
	j, _ := jStore(t)
	ex := &plExec{answers: answers(plAnswer(plPlan())), judge: func() executor.ExecResult { return rateLimited(rateLimitText) }}
	prev, err := NewEngine(ex, uxProber()).WithJournal(j).DoTask(context.Background(), plDoSpec(repoDir, "d-sel"))
	if err != nil || prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE, получили rep=%v err=%v", prev, err)
	}
	sel := &selectExec{answer: winnerB}
	rep, err := NewEngine(sel, uxProber()).WithJournal(j).SelectTask(context.Background(), selectSpec(repoDir, "d-sel"))
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: rep=%v err=%v", rep, err)
	}
	m := readReportMap(t, prev.RunDir)
	if m["entry_mode"] != "do" || m["plan_paid_calls"].(float64) != 1 {
		t.Fatalf("fibe select должен сохранить entry_mode и plan_paid_calls: %v %v", m["entry_mode"], m["plan_paid_calls"])
	}
	rows := jEntries(t, j)
	if len(rows) != 1 || rows[0].EntryMode != "do" || rows[0].FinalStatus != "READY_FOR_REVIEW" || float64(rows[0].PaidCalls) != m["paid_calls"].(float64)+1 {
		t.Fatalf("строка журнала после fibe select: %+v (paid_calls отчёта %v)", rows, m["paid_calls"])
	}
}
