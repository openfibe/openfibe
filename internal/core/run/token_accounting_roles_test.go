package run

// Новые тесты изменения complete-token-accounting (tasks 1.4, 2.1): журнал
// попыток прогона — единый источник событий, отчёта и групп по агентам,
// моделям и полосам; прежний счёт Calls/PaidCalls/полос не меняется.
// Существующие *_test.go не меняются.

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

func taProf(lane config.Lane, model string) config.Profile {
	return config.Profile{Name: "p", Kind: config.KindAPI, Lane: lane, Model: model}
}

// attemptSink имитирует адаптер: каждая отправка фиксируется приёмнику
// (намерение, подтверждение на границе транспорта, usage, завершение).
func attemptSink(l executor.UsageSink, owner, role, model string, band executor.Band, in, out int, timedOut, isErr bool) {
	a := l.Plan(owner, role, model, band)
	l.ConfirmSent(a)
	if in > 0 || out > 0 {
		l.Observe(a, executor.Observation{EventID: a.ID + "-u", Version: 1, Semantics: executor.UsageSnapshot,
			Usage: executor.UsageFields{InputTokens: &in, OutputTokens: &out}})
	}
	switch {
	case timedOut:
		l.NoteGap(a, executor.GapTimedOut)
	case isErr:
		l.NoteGap(a, executor.GapAPIError)
	default:
		l.Finish(a)
	}
}

// Таблица ролей cli-run: обращения всех ролей дают единый снимок по агентам,
// моделям и полосам;успешные и аварийные исходы различимы.
func TestTPTokenAccountingEveryRoleGroups(t *testing.T) {
	roles := []struct {
		role, owner, model string
		band               executor.Band
		in, out            int
		timedOut, isErr    bool
	}{
		{"planner", "task-1", "judge-model", executor.BandPaid, 5, 2, false, false},
		{"test_author", "test-author-1", "local-model", executor.BandFree, 7, 1, false, false},
		{"candidate", "candidate-1", "local-model", executor.BandFree, 7, 0, false, false},
		{"candidate", "candidate-2", "local-model", executor.BandFree, 9, 0, false, false},
		{"judge", "task-1", "judge-model", executor.BandPaid, 4, 0, false, false},
		{"probe_author", "task-1", "judge-model", executor.BandPaid, 0, 0, false, true},
		{"repair", "repair-11", "local-model", executor.BandFree, 3, 1, false, false},
		{"escalate", "escalate-12", "judge-model", executor.BandPaid, 0, 0, true, false},
		{"reviewer", "reviewer-1", "local-model", executor.BandFree, 2, 2, false, false},
	}
	em := newEmitter(nil, "task-1")
	for _, r := range roles {
		attemptSink(em.usageSink(), r.owner, r.role, r.model, r.band, r.in, r.out, r.timedOut, r.isErr)
	}
	_, d := em.snapshotUsage()
	if len(d.Groups) != len(roles) {
		t.Errorf("групп %d, нужно %d", len(d.Groups), len(roles))
	}
	free, paid := 0, 0
	for _, g := range d.Groups {
		switch g.Band {
		case executor.BandFree:
			free += g.TotalInputTokens
		case executor.BandPaid:
			paid += g.TotalInputTokens
		}
	}
	if free != 28 || paid != 9 {
		t.Errorf("сумма полос по группам: free %d, paid %d, нужно 28 и 9", free, paid)
	}
	if d.Gaps[string(executor.GapTimedOut)] != 1 || d.Gaps[string(executor.GapAPIError)] != 1 {
		t.Errorf("пропуски %v, нужно по одному на причину", d.Gaps)
	}
	if d.CallsWithoutUsage != 2 {
		t.Errorf("вызовов без usage %d, нужно 2", d.CallsWithoutUsage)
	}
	if d.Completeness != string(executor.CompletenessPartial) {
		t.Errorf("статус %q, нужен partial", d.Completeness)
	}
}

// Параллельные агенты: два бесплатных кандидата одной модели и платный судья
// другой модели; сумма по агентам и моделям равна итогу (спека cli-run).
func TestTPTokenAccountingParallelCandidates(t *testing.T) {
	em := newEmitter(nil, "task-2")
	attemptSink(em.usageSink(), "candidate-1", "candidate", "m-local", executor.BandFree, 7, 0, false, false)
	attemptSink(em.usageSink(), "candidate-2", "candidate", "m-local", executor.BandFree, 9, 0, false, false)
	attemptSink(em.usageSink(), "task-2", "judge", "m-judge", executor.BandPaid, 4, 0, false, false)
	_, d := em.snapshotUsage()
	free, paid := 0, 0
	for _, g := range d.Groups {
		switch g.Band {
		case executor.BandFree:
			free += g.TotalInputTokens
		default:
			paid += g.TotalInputTokens
		}
	}
	if free != 16 || paid != 4 {
		t.Errorf("полосы: free %d, paid %d, нужно 16 и 4", free, paid)
	}
	if d.Groups[0].Model == d.Groups[2].Model {
		t.Errorf("судья обязан быть в другой модели: %+v", d.Groups)
	}
}

// Счёт прогона не зависит от журнала попыток: Calls, PaidCalls и полосы
// остаются прежними (существующие тесты счёта подтверждают значения).
func TestTPTokenAccountingDoesNotChangeLaneSpend(t *testing.T) {
	em := newEmitter(nil, "task-3")
	em.addTokens(true, 7, 3)
	attemptSink(em.usageSink(), "task-3", "judge", "m", executor.BandPaid, 7, 3, false, false)
	u, _ := em.snapshotUsage()
	if u.Paid.InputTokens != 7 || u.Paid.OutputTokens != 3 {
		t.Errorf("счёт полос изменился: %+v", u)
	}
}

// Нераспределённый остаток старого отчёта выделяется отдельно и не смешивается
// с записями попыток.
func TestTPTokenAccountingUnallocatedRemainder(t *testing.T) {
	em := newEmitter(nil, "task-4")
	em.seedUsage(Usage{
		Paid: Spend{Calls: 1, InputTokens: 10, OutputTokens: 2}, // старый агрегат без записей
		Free: Spend{Calls: 2, InputTokens: 4},
	})
	attemptSink(em.usageSink(), "task-4", "judge", "m", executor.BandPaid, 10, 2, false, false)
	_, d := em.snapshotUsage()
	if d.Unallocated.Calls != 0 || d.Unallocated.InputTokens != 0 {
		t.Errorf("платный остаток покрыт записью попыток: %+v", d.Unallocated)
	}
	if d.UnallocatedFree == nil || d.UnallocatedFree.Calls != 2 || d.UnallocatedFree.InputTokens != 4 {
		t.Errorf("бесплатный остаток потерян: %+v", d.UnallocatedFree)
	}
	u, _ := em.snapshotUsage()
	if u.Paid.Calls != 1 || u.Paid.InputTokens != 10 {
		t.Errorf("старые агрегаты не сохранены: %+v", u.Paid)
	}
	_ = taProf
}

type accountingStub struct{ fail bool }

func (s accountingStub) Run(_ context.Context, r executor.ExecRequest) (executor.ExecResult, error) {
	attemptSink(r.UsageSink, r.UsageOwner, r.UsageRole, r.Profile.Model, executor.BandFree, 7, 2, false, s.fail)
	return executor.ExecResult{IsError: s.fail, InputTokens: 7, OutputTokens: 2}, nil
}

func TestRoleJournalToReport(t *testing.T) {
	for _, role := range []string{"planner", "test_author", "candidate", "critic", "judge", "probe_author", "repair", "escalate", "reviewer"} {
		t.Run(role, func(t *testing.T) {
			var last Event
			em := newEmitter(func(e Event) { last = e }, "task")
			em.journal(t.TempDir())
			for _, fail := range []bool{false, true} {
				var stub executor.Executor = accountingStub{fail}
				_, err := stub.Run(context.Background(), executor.ExecRequest{UsageSink: em.usageSink(), UsageOwner: role + "-1", UsageRole: role, Profile: taProf(config.LaneFree, "local")})
				if err != nil {
					t.Fatal(err)
				}
			}
			var report RunReport
			em.stamp(&report)
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			var got RunReport
			if err = json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			d := got.UsageDetail
			if d == nil || last.UsageDetail == nil || d.Version != last.UsageDetail.Version || *got.Usage != last.Usage || d.Total.Calls != 2 || d.Groups[0].Role != role || d.Total.Partial[executor.GapAPIError] != 1 || d.Models["local"].TotalInputTokens != 14 || got.Usage.Free.InputTokens != 14 {
				t.Fatal(d)
			}
		})
	}
}
