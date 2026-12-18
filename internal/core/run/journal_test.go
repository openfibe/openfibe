package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/stand"
	"github.com/openfibe/openfibe/internal/core/store"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-journal-store: строка журнала после fibe run и fibe select (design §2–§3).

func jStore(t *testing.T) (*store.Journal, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "journal", "journal.db")
	return store.New(path), path
}

func jEntries(t *testing.T, j *store.Journal) []store.Entry {
	t.Helper()
	es, err := j.Entries(context.Background(), "")
	if err != nil {
		t.Fatalf("Entries: %v", err)
	}
	return es
}

func jRepoKey(t *testing.T, dir string) string {
	t.Helper()
	k, err := store.RepoKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// recJournal запоминает строки и состояние контекста в момент записи.
type recJournal struct {
	mu      sync.Mutex
	entries []store.Entry
	ctxErrs []error
	err     error
}

func (r *recJournal) Upsert(ctx context.Context, e store.Entry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, e)
	r.ctxErrs = append(r.ctxErrs, ctx.Err())
	return r.err
}

func (r *recJournal) calls() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.entries)
}

// winnerRun: три кандидата, boundary не пишет исправление (красный гейт), судья выбирает B.
func winnerExec() *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		if strings.Contains(req.SystemAppend, "Angle boundary") {
			return executor.ExecResult{ExitCode: 0}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
}

func judgeUnavailableExec() *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
}

func TestRunTaskJournalEntryMatchesReport(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	j, _ := jStore(t)
	spec := uxSpec(repoDir, "j-fields")
	spec.N = 3
	spec.Class = "bugfix"
	rep, err := NewEngine(winnerExec(), uxProber()).WithJournal(j).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview || len(rep.Candidates) != 3 {
		t.Fatalf("подготовка: ожидали READY_FOR_REVIEW с тремя кандидатами, получили %s, %d", rep.Status, len(rep.Candidates))
	}
	if rep.JournalError != "" {
		t.Fatalf("журнал исправен, а JournalError = %q", rep.JournalError)
	}
	m := readReportMap(t, rep.RunDir)
	runID, _ := m["run_id"].(string)
	if runID == "" || runID != rep.RunID {
		t.Fatalf("report.json: run_id=%q, в отчёте %q", runID, rep.RunID)
	}
	if m["task_class"] != "bugfix" {
		t.Fatalf("report.json: task_class=%v", m["task_class"])
	}
	if s, _ := m["started_at"].(string); s == "" {
		t.Fatalf("report.json: нет started_at")
	}
	if _, ok := m["journal_error"]; ok {
		t.Fatalf("report.json не должен содержать journal_error")
	}

	es := jEntries(t, j)
	if len(es) != 1 {
		t.Fatalf("ожидали одну строку журнала, получили %d", len(es))
	}
	e := es[0]
	checks := []struct {
		name      string
		got, want any
	}{
		{"run_id", e.RunID, runID},
		{"task_id", e.TaskID, "j-fields"},
		{"repo", e.Repo, jRepoKey(t, repoDir)},
		{"class", e.Class, "bugfix"},
		{"entry_mode", e.EntryMode, "run"},
		{"workflow", e.Workflow, "best_of_n"},
		{"slider", e.Slider, string(rep.Slider)},
		{"gate_mode", e.GateMode, string(rep.GateMode)},
		{"local_model", e.LocalModel, "qwen/qwen4-35b-a3b"},
		{"jobs", e.Jobs, 2},
		{"candidates_total", e.CandidatesTotal, 3},
		{"candidates_green", e.CandidatesGreen, 2},
		{"used_test_author", e.UsedTestAuthor, false},
		{"judge_verdict", e.JudgeVerdict, "winner"},
		{"judge_rejected_green", e.JudgeRejectedGreen, false},
		{"used_repair", e.UsedRepair, false},
		{"used_escalate", e.UsedEscalate, false},
		{"final_status", e.FinalStatus, "READY_FOR_REVIEW"},
		{"paid_calls", e.PaidCalls, rep.PaidCalls},
		{"local_in_tokens", e.LocalInTokens, rep.LocalInTokens},
		{"local_out_tokens", e.LocalOutTokens, rep.LocalOutTokens},
		{"wall_sec", e.WallSec, rep.WallSeconds},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %v, ожидали %v", c.name, c.got, c.want)
		}
	}
	if rep.StartedAt.IsZero() || !e.StartedAt.Equal(rep.StartedAt) {
		t.Errorf("started_at = %v, в отчёте %v", e.StartedAt, rep.StartedAt)
	}
}

func TestRunTaskJournalTwoRunsSameIDWriteTwoRows(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	j, _ := jStore(t)
	var ids []string
	for i := 0; i < 2; i++ {
		rep, err := NewEngine(judgeUnavailableExec(), uxProber()).WithJournal(j).RunTask(context.Background(), uxSpec(repoDir, "j-twice"))
		if err != nil || rep.Status != StatusJudgeUnavailable {
			t.Fatalf("прогон %d: status=%v err=%v", i+1, rep, err)
		}
		id, _ := readReportMap(t, rep.RunDir)["run_id"].(string)
		ids = append(ids, id)
	}
	if ids[0] == "" || ids[0] == ids[1] {
		t.Fatalf("run_id прогонов должны быть непустыми и разными: %v", ids)
	}
	es := jEntries(t, j)
	if len(es) != 2 {
		t.Fatalf("ожидали две строки, получили %d", len(es))
	}
	got := map[string]bool{es[0].RunID: true, es[1].RunID: true}
	for _, id := range ids {
		if !got[id] {
			t.Fatalf("в журнале нет строки run_id=%s: %+v", id, es)
		}
	}
	for _, e := range es {
		if e.TaskID != "j-twice" || e.FinalStatus != "JUDGE_UNAVAILABLE" {
			t.Fatalf("строка: %+v", e)
		}
	}
}

func TestRunTaskJournalSkipsPreflightFailure(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	if err := os.WriteFile(filepath.Join(repoDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "commit", "-qam", "база уже исправлена")
	cmd.Dir = repoDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
	j, path := jStore(t)
	rep, err := NewEngine(winnerExec(), uxProber()).WithJournal(j).RunTask(context.Background(), uxSpec(repoDir, "j-green-base"))
	if err == nil || rep != nil {
		t.Fatalf("зелёная база при --frozen-tests — ошибка без отчёта, получили rep=%v err=%v", rep, err)
	}
	if _, sErr := os.Stat(path); !errors.Is(sErr, os.ErrNotExist) {
		t.Fatalf("журнал не должен создаваться при провале предполётной проверки (stat: %v)", sErr)
	}
}

func TestRunTaskJournalRecordsInterruptedOnLiveContext(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(c context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			cancel()
			<-c.Done()
			return executor.ExecResult{}, c.Err()
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rj := &recJournal{}
	rep, err := NewEngine(ex, uxProber()).WithJournal(rj).RunTask(ctx, uxSpec(repoDir, "j-int"))
	if !errors.Is(err, context.Canceled) || rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("подготовка: ожидали INTERRUPTED, получили rep=%v err=%v", rep, err)
	}
	if rj.calls() != 1 {
		t.Fatalf("прерванный прогон должен записать одну строку, записей %d", rj.calls())
	}
	if rj.entries[0].FinalStatus != "INTERRUPTED" || rj.entries[0].RunID != rep.RunID {
		t.Fatalf("строка: %+v", rj.entries[0])
	}
	if rj.ctxErrs[0] != nil {
		t.Fatalf("запись в журнал должна идти на неотменённом контексте, получили %v", rj.ctxErrs[0])
	}
}

type countingProber struct {
	calls int32
	inner *stubProber
}

func (p *countingProber) Probe(ctx context.Context, prof config.Profile) (*stand.ProbeResult, error) {
	atomic.AddInt32(&p.calls, 1)
	return p.inner.Probe(ctx, prof)
}

func TestRunTaskUnknownClassStopsBeforeAnything(t *testing.T) {
	repoDir := initDemoRepo(t)
	var execCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		atomic.AddInt32(&execCalls, 1)
		return executor.ExecResult{}, nil
	}}
	pr := &countingProber{inner: uxProber()}
	rj := &recJournal{}
	spec := uxSpec(repoDir, "j-badclass")
	spec.Class = "docs"
	rep, err := NewEngine(ex, pr).WithJournal(rj).RunTask(context.Background(), spec)
	if !errors.Is(err, store.ErrUnknownClass) || rep != nil {
		t.Fatalf("неизвестный класс: ожидали ErrUnknownClass без отчёта, получили rep=%v err=%v", rep, err)
	}
	if execCalls != 0 || pr.calls != 0 || rj.calls() != 0 {
		t.Fatalf("до проверки класса ничего не должно выполняться: exec=%d probe=%d journal=%d", execCalls, pr.calls, rj.calls())
	}
	if _, sErr := os.Stat(filepath.Join(repoDir, ".fibe")); !errors.Is(sErr, os.ErrNotExist) {
		t.Fatalf("каталог .fibe не должен создаваться (stat: %v)", sErr)
	}
}

func TestRunTaskNoClassLeavesClassEmpty(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	j, _ := jStore(t)
	rep, err := NewEngine(judgeUnavailableExec(), uxProber()).WithJournal(j).RunTask(context.Background(), uxSpec(repoDir, "j-noclass"))
	if err != nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: rep=%v err=%v", rep, err)
	}
	m := readReportMap(t, rep.RunDir)
	if _, ok := m["task_class"]; ok {
		t.Fatalf("без --class report.json не должен содержать task_class: %v", m["task_class"])
	}
	if id, _ := m["run_id"].(string); id == "" {
		t.Fatalf("report.json должен содержать run_id")
	}
	es := jEntries(t, j)
	if len(es) != 1 || es[0].Class != "" {
		t.Fatalf("строка без класса: %+v", es)
	}
}

func TestRunTaskJournalFailureKeepsOutcome(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	journals := map[string]Journal{
		"ошибка записи":              &recJournal{err: errors.New("диск полон")},
		"путь внутри обычного файла": store.New(filepath.Join(file, "journal.db")),
	}
	for name, jr := range journals {
		t.Run(name, func(t *testing.T) {
			repoDir := initDemoRepo(t)
			rep, err := NewEngine(winnerExec(), uxProber()).WithJournal(jr).RunTask(context.Background(), uxSpec(repoDir, "j-fail"))
			if err != nil {
				t.Fatalf("сбой журнала не должен быть ошибкой прогона: %v", err)
			}
			if rep.Status != StatusReadyForReview || !branchExists(t, repoDir, "fibe/j-fail") {
				t.Fatalf("исход должен остаться READY_FOR_REVIEW с веткой, получили %s", rep.Status)
			}
			if rep.JournalError == "" {
				t.Fatalf("JournalError должен называть причину сбоя журнала")
			}
			if rj, ok := jr.(*recJournal); ok && !strings.Contains(rep.JournalError, "диск полон") {
				t.Fatalf("JournalError = %q, ожидали причину %v", rep.JournalError, rj.err)
			}
			if _, ok := readReportMap(t, rep.RunDir)["journal_error"]; ok {
				t.Fatalf("journal_error не попадает в report.json")
			}
		})
	}
}

func TestRunTaskJournalRepairRejectsGreen(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return judgeAnswer("winner", "A"), nil
		}
		if strings.Contains(req.Prompt, "Findings of the previous check") {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(repairVariant), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rj := &recJournal{}
	rep, err := NewEngine(ex, uxProber()).WithJournal(rj).RunTask(context.Background(), uxSpec(repoDir, "j-repair"))
	if err != nil || rep.Repair == nil {
		t.Fatalf("подготовка: ожидали прогон с repair(1), получили rep=%+v err=%v", rep, err)
	}
	if rj.calls() != 1 {
		t.Fatalf("ожидали одну запись, получили %d", rj.calls())
	}
	e := rj.entries[0]
	if !e.JudgeRejectedGreen || !e.UsedRepair || e.UsedEscalate || e.CandidatesGreen != 2 {
		t.Fatalf("строка после отбраковки зелёных кандидатов: %+v", e)
	}
}

// --- journalEntry: чистая функция ---

func TestJournalEntryNoGreenWithRepair(t *testing.T) {
	rep := &RunReport{
		RunID:      "r",
		Status:     StatusNeedsHuman,
		Candidates: []swarm.CandidateResult{{Index: 1}, {Index: 2, GatePassed: false}},
		Repair:     &swarm.CandidateResult{Index: 3, GatePassed: true},
	}
	e := journalEntry(rep, "/repo")
	if e.CandidatesGreen != 0 || e.JudgeRejectedGreen || !e.UsedRepair || e.CandidatesTotal != 2 {
		t.Fatalf("без зелёных кандидатов отбраковки нет: %+v", e)
	}
}

func TestJournalEntryGreenExcludesDQ(t *testing.T) {
	rep := &RunReport{
		Candidates: []swarm.CandidateResult{
			{Index: 1, GatePassed: true},
			{Index: 2, GatePassed: true, DQ: gate.DQTestTampered},
			{Index: 3, GatePassed: false},
		},
		Judge:     &selector.JudgeVerdict{Verdict: "all_incomplete"},
		Escalated: true,
	}
	e := journalEntry(rep, "/repo")
	if e.CandidatesGreen != 1 || !e.JudgeRejectedGreen || e.JudgeVerdict != "all_incomplete" || !e.UsedEscalate || e.UsedRepair {
		t.Fatalf("строка: %+v", e)
	}
}

func TestJournalEntryProbesOnWinner(t *testing.T) {
	probes := &selector.ProbeMatrix{
		FileNames: []string{"p1_test.go", "p2_test.go"},
		Results: map[string]map[int]string{
			"p1_test.go": {1: "pass", 2: "fail"},
			"p2_test.go": {1: "fail", 2: "fail"},
		},
	}
	e := journalEntry(&RunReport{Probes: probes, WinnerIndex: 1}, "/repo")
	if e.ProbesTotal != 2 || e.ProbesPassed != 1 {
		t.Fatalf("зонды на победителе: total=%d passed=%d, ожидали 2 и 1", e.ProbesTotal, e.ProbesPassed)
	}
	e = journalEntry(&RunReport{Probes: probes}, "/repo")
	if e.ProbesTotal != 2 || e.ProbesPassed != 0 {
		t.Fatalf("без победителя: total=%d passed=%d, ожидали 2 и 0", e.ProbesTotal, e.ProbesPassed)
	}
	e = journalEntry(&RunReport{}, "/repo")
	if e.ProbesTotal != 0 || e.ProbesPassed != 0 {
		t.Fatalf("без зондов: %+v", e)
	}
}

func TestJournalEntryModelAndJobs(t *testing.T) {
	cands := []swarm.CandidateResult{
		{Index: 1, Lane: config.LanePaid, Model: "sonnet"},
		{Index: 2, Lane: config.LaneFree, Model: "qwen/local"},
	}
	e := journalEntry(&RunReport{Candidates: cands}, "/repo")
	if e.LocalModel != "qwen/local" || e.Jobs != 0 {
		t.Fatalf("без блока stand: model=%q jobs=%d", e.LocalModel, e.Jobs)
	}
	e = journalEntry(&RunReport{Candidates: cands, Stand: &stand.ProbeResult{ModelID: "qwen/q", OptimalJobs: 3}}, "/repo")
	if e.LocalModel != "qwen/q" || e.Jobs != 3 {
		t.Fatalf("с блоком stand: model=%q jobs=%d", e.LocalModel, e.Jobs)
	}
	e = journalEntry(&RunReport{}, "/repo")
	if e.LocalModel != "" || e.Jobs != 0 {
		t.Fatalf("без stand и кандидатов: model=%q jobs=%d", e.LocalModel, e.Jobs)
	}
}

func TestJournalEntryCopiesReportFields(t *testing.T) {
	started := time.Date(2026, 12, 7, 1, 2, 3, 0, time.UTC)
	rep := &RunReport{
		RunID: "rid", TaskID: "tid", TaskClass: "perf_sec", Status: StatusReadyForReviewUnjudged,
		Slider: SliderCheap, GateMode: gate.ModeRegression, PaidCalls: 0,
		LocalInTokens: 10, LocalOutTokens: 20, WallSeconds: 12.5, StartedAt: started,
		TestAuthor: &TestAuthorReport{},
	}
	e := journalEntry(rep, "/r")
	if e.RunID != "rid" || e.TaskID != "tid" || e.Class != "perf_sec" || e.Repo != "/r" ||
		e.FinalStatus != "READY_FOR_REVIEW_UNJUDGED" || e.Slider != "cheap" || e.GateMode != "regression" ||
		e.LocalInTokens != 10 || e.LocalOutTokens != 20 || e.WallSec != 12.5 || !e.StartedAt.Equal(started) ||
		!e.UsedTestAuthor || e.EntryMode != "run" || e.Workflow != "best_of_n" || e.JudgeVerdict != "" {
		t.Fatalf("строка из отчёта: %+v", e)
	}
}

// --- fibe select ---

func jJudgeUnavailableRun(t *testing.T, repoDir, taskID, class string, jr Journal) *RunReport {
	t.Helper()
	spec := uxSpec(repoDir, taskID)
	spec.Class = class
	eng := NewEngine(judgeUnavailableExec(), uxProber())
	if jr != nil {
		eng = eng.WithJournal(jr)
	}
	rep, err := eng.RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: ожидали JUDGE_UNAVAILABLE, получили rep=%v err=%v", rep, err)
	}
	return rep
}

func TestSelectTaskJournalUpdatesRow(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	j, _ := jStore(t)
	prev := jJudgeUnavailableRun(t, repoDir, "j-sel", "feature", j)
	before := readReportMap(t, prev.RunDir)
	rows := jEntries(t, j)
	if len(rows) != 1 || rows[0].FinalStatus != "JUDGE_UNAVAILABLE" {
		t.Fatalf("подготовка: строка JUDGE_UNAVAILABLE, получили %+v", rows)
	}
	started := rows[0].StartedAt

	ex := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex, uxProber()).WithJournal(j).SelectTask(context.Background(), selectSpec(repoDir, "j-sel"))
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: rep=%v err=%v", rep, err)
	}
	after := readReportMap(t, prev.RunDir)
	for _, k := range []string{"run_id", "started_at", "task_class"} {
		if after[k] != before[k] || after[k] == nil {
			t.Fatalf("fibe select должен сохранить %s: было %v, стало %v", k, before[k], after[k])
		}
	}
	rows = jEntries(t, j)
	if len(rows) != 1 {
		t.Fatalf("fibe select обновляет строку, а не добавляет: %d строк", len(rows))
	}
	e := rows[0]
	if e.RunID != before["run_id"] || e.FinalStatus != "READY_FOR_REVIEW" || e.JudgeVerdict != "winner" || e.Class != "feature" {
		t.Fatalf("строка после выбора: %+v", e)
	}
	if float64(e.PaidCalls) != after["paid_calls"].(float64) {
		t.Fatalf("paid_calls строки %d, в report.json %v", e.PaidCalls, after["paid_calls"])
	}
	if !e.StartedAt.Equal(started) {
		t.Fatalf("started_at изменился: %v, было %v", e.StartedAt, started)
	}
}

func TestSelectTaskJournalJudgeUnavailableAgain(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	j, _ := jStore(t)
	prev := jJudgeUnavailableRun(t, repoDir, "j-sel-again", "", j)
	paidBefore := jEntries(t, j)[0].PaidCalls

	ex := &selectExec{answer: func() executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, _ := NewEngine(ex, uxProber()).WithJournal(j).SelectTask(context.Background(), selectSpec(repoDir, "j-sel-again"))
	if rep == nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: повторный отказ судьи, получили %v", rep)
	}
	rows := jEntries(t, j)
	paidOnDisk := readReportMap(t, prev.RunDir)["paid_calls"].(float64)
	if len(rows) != 1 || rows[0].FinalStatus != "JUDGE_UNAVAILABLE" || float64(rows[0].PaidCalls) != paidOnDisk || rows[0].PaidCalls != paidBefore+1 {
		t.Fatalf("строка после повторного отказа: %+v (paid_calls в report.json %v, до выбора %d)", rows, paidOnDisk, paidBefore)
	}
}

func TestSelectTaskJournalCreatesMissingRow(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := jJudgeUnavailableRun(t, repoDir, "j-sel-missing", "test", nil) // fibe run без журнала
	m := readReportMap(t, prev.RunDir)

	j, _ := jStore(t)
	ex := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex, uxProber()).WithJournal(j).SelectTask(context.Background(), selectSpec(repoDir, "j-sel-missing"))
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: rep=%v err=%v", rep, err)
	}
	rows := jEntries(t, j)
	if len(rows) != 1 {
		t.Fatalf("ожидали созданную строку, получили %d", len(rows))
	}
	e := rows[0]
	if e.RunID != m["run_id"] || e.Class != "test" || !e.StartedAt.Equal(prev.StartedAt) || e.FinalStatus != "READY_FOR_REVIEW" || e.Repo != jRepoKey(t, repoDir) {
		t.Fatalf("созданная строка: %+v (run_id отчёта %v, started_at %v)", e, m["run_id"], prev.StartedAt)
	}
}

func TestSelectTaskJournalUntouchedOnRefusal(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := jJudgeUnavailableRun(t, repoDir, "j-sel-budget", "", nil)
	m := readReportMap(t, prev.RunDir)
	m["paid_calls"] = m["max_paid_calls"]
	writeReportMap(t, prev.RunDir, m)

	rj := &recJournal{}
	ex := &selectExec{answer: winnerB}
	_, err := NewEngine(ex, uxProber()).WithJournal(rj).SelectTask(context.Background(), selectSpec(repoDir, "j-sel-budget"))
	if err == nil || ex.judgeCalls != 0 {
		t.Fatalf("подготовка: отказ до вызова судьи, получили err=%v judge=%d", err, ex.judgeCalls)
	}
	if rj.calls() != 0 {
		t.Fatalf("отказ до вызова судьи не должен трогать журнал, записей %d", rj.calls())
	}
}

func TestSelectTaskJournalSkipsReportWithoutRunID(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev := jJudgeUnavailableRun(t, repoDir, "j-sel-old", "", nil)
	m := readReportMap(t, prev.RunDir)
	delete(m, "run_id")
	writeReportMap(t, prev.RunDir, m)

	rj := &recJournal{}
	ex := &selectExec{answer: winnerB}
	rep, err := NewEngine(ex, uxProber()).WithJournal(rj).SelectTask(context.Background(), selectSpec(repoDir, "j-sel-old"))
	if err != nil || rep.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: rep=%v err=%v", rep, err)
	}
	if rj.calls() != 0 || rep.JournalError != "" {
		t.Fatalf("отчёт без run_id: записей %d, JournalError %q", rj.calls(), rep.JournalError)
	}
}
