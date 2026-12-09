package run

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Замороженные тесты круга fix1 change'а quality-cross-family (ревью c43af86):
// причина выбора платного кандидата и независимость отбора от поля lane профиля.

// qcf1Exec различает роли по семейству и режиму, а не по полосе: полоса в этих тестах неверна.
type qcf1Exec struct {
	mu           sync.Mutex
	judge        func() executor.ExecResult
	judgePrompts []string
}

func (e *qcf1Exec) Run(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	switch {
	case req.Mode == executor.ModeReadOnly && req.Profile.Family == "claude":
		e.judgePrompts = append(e.judgePrompts, req.Prompt)
		return e.judge(), nil
	case req.Mode == executor.ModeImplement && req.Profile.Family == "claude":
		qcfWrite(qcfGreenPaid)(req)
	case req.Mode == executor.ModeImplement:
		writeFix(req)
	}
	return executor.ExecResult{ExitCode: 0}, nil
}

func qcf1Spec(repoDir, id string, slider Slider, profile string, lane config.Lane) RunSpec {
	spec := uxSpec(repoDir, id)
	spec.Slider = slider
	p := spec.Config.Profiles[profile]
	p.Lane = lane
	spec.Config.Profiles[profile] = p
	return spec
}

// Сценарий «Полоса локального профиля указана неверно».
func TestCrossFamilyLocalProfileOnPaidLane(t *testing.T) {
	t.Parallel()
	e := &qcf1Exec{judge: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(e, uxProber()).RunTask(context.Background(), qcf1Spec(initDemoRepo(t), "qcf1-bal", SliderBalanced, "basalt", config.LanePaid))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusReadyForReview || len(e.judgePrompts) != 1 || rep.PaidPick != "" || rep.AuthorFamily != "qwen" {
		t.Fatalf("--balanced: статус %s, судья вызван %d раз, paid_pick %q, автор %q", rep.Status, len(e.judgePrompts), rep.PaidPick, rep.AuthorFamily)
	}

	e = &qcf1Exec{judge: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err = NewEngine(e, uxProber()).RunTask(context.Background(), qcf1Spec(initDemoRepo(t), "qcf1-cheap", SliderCheap, "basalt", config.LanePaid))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusReadyForReviewUnjudged || len(e.judgePrompts) != 0 || rep.PaidPick != "" {
		t.Fatalf("--cheap: статус %s, судья вызван %d раз, paid_pick %q", rep.Status, len(e.judgePrompts), rep.PaidPick)
	}
}

// Сценарий «Полоса платного профиля указана неверно».
func TestCrossFamilyPaidProfileOnFreeLane(t *testing.T) {
	t.Parallel()
	e := &qcf1Exec{judge: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err := NewEngine(e, uxProber()).RunTask(context.Background(), qcf1Spec(initDemoRepo(t), "qcf1-free", SliderQuality, "claude-sonnet", config.LaneFree))
	if err != nil {
		t.Fatal(err)
	}
	if len(e.judgePrompts) != 1 || strings.Contains(e.judgePrompts[0], qcfPaidMark) {
		t.Fatalf("судья не должен видеть патч своего семейства (вызовов %d):\n%s", len(e.judgePrompts), strings.Join(e.judgePrompts, "\n---\n"))
	}
	if rep.Status != StatusReadyForReview || rep.AuthorFamily != "qwen" {
		t.Fatalf("статус %s, автор %q", rep.Status, rep.AuthorFamily)
	}
}

// Тот же сценарий после отказа судьи: платный кандидат узнаётся по семейству и берётся
// без нового платного вызова.
func TestCrossFamilyPaidProfileOnFreeLaneTakenAfterRejection(t *testing.T) {
	t.Parallel()
	e := &qcf1Exec{judge: func() executor.ExecResult { return judgeAnswer("all_incomplete", "") }}
	rep, err := NewEngine(e, uxProber()).RunTask(context.Background(), qcf1Spec(initDemoRepo(t), "qcf1-free-rej", SliderQuality, "claude-sonnet", config.LaneFree))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusReadyForReview || rep.AuthorFamily != "claude" || rep.PaidPick != PaidPickJudgeRejected {
		t.Fatalf("статус %s, автор %q, paid_pick %q", rep.Status, rep.AuthorFamily, rep.PaidPick)
	}
	if len(e.judgePrompts) != 1 {
		t.Fatalf("судья вызван %d раз", len(e.judgePrompts))
	}
}

// Сценарий «Полоса локального профиля неверна при повторном выборе»: семейство автора
// берётся из отчёта, в том числе когда стенд его не назвал.
func TestSelectLocalProfileOnPaidLane(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	spec := qcf1Spec(repoDir, "qcf1-sel", SliderBalanced, "basalt", config.LanePaid)
	prober := uxProber()
	prober.res.Family = ""
	e := &qcf1Exec{judge: func() executor.ExecResult { return rateLimited(rateLimitText) }}
	rep, err := NewEngine(e, prober).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовка: %v, %+v", err, rep)
	}
	se := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "A") }}
	rep, err = NewEngine(se, prober).SelectTask(context.Background(), selectSpec(repoDir, "qcf1-sel"))
	if err != nil || rep.Status != StatusReadyForReview || se.prompt() == "" {
		t.Fatalf("fibe select: %v, %+v", err, rep)
	}
}

// Сценарии «Локальные красные…», «Судья отклонил локальных», «Бюджет кончился до судьи»:
// причина в paid_pick, строка итога и журнал.
func TestPaidPickReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		id       string
		local    func(executor.ExecRequest)
		verdict  string
		budget   int
		pick     PaidPick
		summary  string
		rejected bool
	}{
		{"qcf1-nogreen", nil, "winner", 0, "no_green", "no local candidate passed the gate", false},
		{"qcf1-rejected", writeFix, "all_incomplete", 0, "judge_rejected", "the judge rejected every local candidate", true},
		{"qcf1-budget", writeFix, "winner", 1, "not_judged", "local candidates were not reviewed", false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			e := &qcfExec{local: tc.local, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge(tc.verdict, "")}
			rep, repoDir := qcfRun(t, e, tc.id, func(s *RunSpec) {
				if tc.budget > 0 {
					s.MaxPaidCalls = tc.budget
				}
			})
			qcfPaidWon(t, e, rep, repoDir, tc.id)
			if rep.PaidPick != tc.pick || !strings.Contains(rep.Judge.Summary, tc.summary) {
				t.Fatalf("paid_pick %q, итог %q", rep.PaidPick, rep.Judge.Summary)
			}
			if got := readReportMap(t, rep.RunDir)["paid_pick"]; got != string(tc.pick) {
				t.Fatalf("report.json: paid_pick = %v", got)
			}
			if got := journalEntry(rep, "/repo").JudgeRejectedGreen; got != tc.rejected {
				t.Fatalf("judge_rejected_green = %v, ожидали %v", got, tc.rejected)
			}
		})
	}
}

// Красный платный кандидат победителем не стал: paid_pick нет в отчёте.
func TestPaidPickAbsentWhenPaidNotTaken(t *testing.T) {
	t.Parallel()
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "A")}
	rep, _ := qcfRun(t, e, "qcf1-local", nil)
	if _, ok := readReportMap(t, rep.RunDir)["paid_pick"]; ok || rep.PaidPick != "" {
		t.Fatalf("победил локальный, paid_pick = %q", rep.PaidPick)
	}
}

func TestJournalRejectedGreenNeedsGreen(t *testing.T) {
	rep := &RunReport{
		Candidates: []swarm.CandidateResult{{Index: 1}, {Index: 2}},
		Judge:      &selector.JudgeVerdict{Verdict: "winner", WinnerIndex: 2},
		PaidPick:   PaidPickJudgeRejected,
	}
	if journalEntry(rep, "/repo").JudgeRejectedGreen {
		t.Fatal("без зелёных кандидатов отбраковки зелёных нет")
	}
}
