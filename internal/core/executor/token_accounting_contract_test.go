package executor

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// intptr — значение поля usage: отсутствие поля выражается nil, явный ноль —
// intptr(0); неизвестное значение не заменяется нулём.
func intptr(v int) *int { return &v }

func TestAttemptIdentityPlanRetryCancel(t *testing.T) {
	l := NewAttemptLedger()

	a := l.Plan("swarm-1", "candidate", "qwen/qwen4-35b-a3b", BandFree)
	if a.ID == "" {
		t.Fatal("намерение попытки обязано иметь уникальный ID")
	}
	if a.Owner != "swarm-1" || a.Role != "candidate" || a.Model != "qwen/qwen4-35b-a3b" || a.Band != BandFree {
		t.Errorf("намерение не сохраняет владельца, роль, модель и полосу: %+v", a)
	}
	b := l.Plan("swarm-2", "critic", "qwen/qwen4-35b-a3b", BandFree)
	if b.ID == a.ID {
		t.Errorf("две попытки не могут иметь один ID: %q", a.ID)
	}

	l.ConfirmSent(a)
	retry := l.Retry(a)
	if retry.ID == a.ID || retry.ID == "" {
		t.Errorf("повтор обязан получить новый ID attempts: исход %q, повтор %q", a.ID, retry.ID)
	}
	if retry.Role != a.Role || retry.Model != a.Model || retry.Band != a.Band {
		t.Errorf("повтор наследует роль, модель и полосу: %+v", retry)
	}

	c := l.Plan("swarm-3", "repair", "qwen/qwen4-35b-a3b", BandPaid)
	l.Cancel(c) // отмена до отправки
	p := l.Project()
	if p.Calls != 1 {
		t.Errorf("отмена до отправки создала обращение: Calls=%d", p.Calls)
	}
	if p.UncertainSends != 0 {
		t.Errorf("отмена до отправки помечена как неопределённая отправка: %d", p.UncertainSends)
	}
}

func TestAttemptUncertainSendIsSeparate(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.MarkSendUncertain(a) // сбой транспорта: отправка могла пройти, но не подтверждена

	p := l.Project()
	if p.UncertainSends != 1 {
		t.Errorf("неопределённая отправка обязана отражаться отдельно: UncertainSends=%d", p.UncertainSends)
	}
}

func TestProjectionZeroVersusMissingUsage(t *testing.T) {
	l := NewAttemptLedger()

	// Отправленный запрос отменён пользователем, второй истёк по времени —
	// оба без usage.
	c1 := l.Plan("o1", "candidate", "m", BandFree)
	l.ConfirmSent(c1)
	l.NoteGap(c1, GapCancelled)
	c2 := l.Plan("o2", "candidate", "m", BandFree)
	l.ConfirmSent(c2)
	l.NoteGap(c2, GapTimedOut)

	p := l.Project()
	if p.Completeness != CompletenessUnknown {
		t.Errorf("вызовы без usage: статус %q, нужен unknown", p.Completeness)
	}
	if p.Gaps[GapCancelled] != 1 || p.Gaps[GapTimedOut] != 1 {
		t.Errorf("пропусков %v, нужно по одному на причину", p.Gaps)
	}
	if p.CallsWithoutUsage != 2 {
		t.Errorf("вызовов совсем без usage: %d, нужно 2", p.CallsWithoutUsage)
	}

	// Полный явный ноль: новая попытка complete, группа partial, пропуски те же.
	z := l.Plan("o3", "candidate", "m", BandFree)
	l.ConfirmSent(z)
	l.Observe(z, Observation{
		EventID:   "ev-zero",
		Version:   1,
		Semantics: UsageDelta,
		Usage: UsageFields{
			InputTokens:              intptr(0),
			CacheReadInputTokens:     intptr(0),
			CacheCreationInputTokens: intptr(0),
			OutputTokens:             intptr(0),
		},
	})

	p = l.Project()
	if p.Completeness != CompletenessPartial {
		t.Errorf("группа со статусом %q, нужна partial (ноль — не пропуск)", p.Completeness)
	}
	if p.Gaps[GapCancelled] != 1 || p.Gaps[GapTimedOut] != 1 {
		t.Errorf("пропуски изменились: %v", p.Gaps)
	}
	if p.TotalInputTokens != 0 || p.OutputTokens != 0 {
		t.Errorf("явный ноль не сохранён как ноль: %+v", p)
	}
	if p.Calls != 3 {
		t.Errorf("отправленных обращений %d, нужно 3", p.Calls)
	}
}

func TestProjectionDeltasDedupByEventIDAndFinalSnapshot(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)

	// Две разные дельты по 3; первая доставляется повторно тем же ID события.
	l.Observe(a, Observation{EventID: "d1", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{InputTokens: intptr(9), OutputTokens: intptr(3)}})
	l.Observe(a, Observation{EventID: "d1", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{OutputTokens: intptr(3)}}) // повторная доставка — по ID, не по значению

	p := l.Project()
	if p.OutputTokens != 3 {
		t.Fatalf("повтор события d1 учтён дважды: output=%d, нужно 3", p.OutputTokens)
	}

	// Вторая дельта с тем же числовым значением, но другим ID — считается.
	l.Observe(a, Observation{EventID: "d2", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{OutputTokens: intptr(3)}})
	p = l.Project()
	if p.OutputTokens != 6 {
		t.Fatalf("равные дельты с разными ID схлопнуты по значению: output=%d, нужно 6", p.OutputTokens)
	}

	// Финальный снимок подтверждает итог и не суммируется с дельтами.
	l.Observe(a, Observation{EventID: "s1", Version: 1, Semantics: UsageSnapshot,
		Usage: UsageFields{InputTokens: intptr(9), OutputTokens: intptr(6)}})
	p = l.Project()
	if p.OutputTokens != 6 || p.TotalInputTokens != 9 {
		t.Errorf("снимок не заменил дельты: %+v", p)
	}
	if p.Completeness != CompletenessComplete {
		t.Errorf("статус %q, нужен complete", p.Completeness)
	}
}

func TestProjectionSnapshotsInterrupted(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.Observe(a, Observation{EventID: "s1", Version: 1, Semantics: UsageSnapshot,
		Usage: UsageFields{InputTokens: intptr(7), OutputTokens: intptr(2)}})
	l.Observe(a, Observation{EventID: "s1", Version: 2, Semantics: UsageSnapshot,
		Usage: UsageFields{InputTokens: intptr(7), OutputTokens: intptr(5)}})
	l.NoteGap(a, GapStreamBroken) // обрыв до финала

	p := l.Project()
	if p.OutputTokens != 5 {
		t.Errorf("снимки 2 и 5 с обрывом: output=%d, нужно 5 (снимок заменяет по версии)", p.OutputTokens)
	}
	if p.Completeness != CompletenessPartial {
		t.Errorf("статус %q, нужен partial", p.Completeness)
	}
	if p.Gaps[GapStreamBroken] != 1 {
		t.Errorf("причина обрыва не сохранена: %v", p.Gaps)
	}
}

func TestProjectionCacheSplitOfInput(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.Observe(a, Observation{EventID: "u1", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{
			InputTokens:              intptr(100), // общий вход вместе с кэшем
			CacheReadInputTokens:     intptr(30),
			CacheCreationInputTokens: intptr(10),
			OutputTokens:             intptr(5),
		}})

	p := l.Project()
	if p.TotalInputTokens != 100 {
		t.Errorf("общий вход %d, нужно 100", p.TotalInputTokens)
	}
	if p.OrdinaryInputTokens != 60 {
		t.Errorf("обычный вход %d, нужно 60 (100 − 30 − 10)", p.OrdinaryInputTokens)
	}
	if p.CacheReadInputTokens != 30 || p.CacheCreationInputTokens != 10 {
		t.Errorf("кэш разнесён неверно: read=%d, creation=%d", p.CacheReadInputTokens, p.CacheCreationInputTokens)
	}
	if p.OutputTokens != 5 {
		t.Errorf("выход %d, нужно 5", p.OutputTokens)
	}
}

func TestProjectionUsageBeforeContentParse(t *testing.T) {
	// Usage извлекается до разбора Content: при неверном Content итог попытки
	// остаётся 12 входных и 3 выходных.
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.Observe(a, Observation{EventID: "u1", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{InputTokens: intptr(12), OutputTokens: intptr(3)}})

	p := l.Project()
	if p.TotalInputTokens != 12 || p.OutputTokens != 3 || p.Calls != 1 {
		t.Errorf("невалидный Content потерял usage: %+v", p)
	}
}

func TestProjectionAPIErrorAndRetry(t *testing.T) {
	l := NewAttemptLedger()
	a1 := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a1)
	l.Observe(a1, Observation{EventID: "u1", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{InputTokens: intptr(4)}}) // выхода нет
	l.NoteGap(a1, GapAPIError)

	a2 := l.Retry(a1)
	l.ConfirmSent(a2)
	l.Observe(a2, Observation{EventID: "u2", Version: 1, Semantics: UsageDelta,
		Usage: UsageFields{InputTokens: intptr(6), OutputTokens: intptr(2)}})

	p := l.Project()
	if p.Calls != 2 {
		t.Errorf("обращений %d, нужно 2", p.Calls)
	}
	if p.TotalInputTokens != 10 {
		t.Errorf("входных %d, нужно 10", p.TotalInputTokens)
	}
	if p.OutputTokens != 2 {
		t.Errorf("известных выходных %d, нужно 2", p.OutputTokens)
	}
	if p.Completeness != CompletenessPartial {
		t.Errorf("статус %q, нужен partial: отсутствие первого выхода отмечено", p.Completeness)
	}
	if p.Gaps[GapAPIError] != 1 {
		t.Errorf("причина ошибки API не сохранена: %v", p.Gaps)
	}
	if p.CallsWithoutUsage != 0 {
		t.Errorf("вызовов без usage %d, нужно 0", p.CallsWithoutUsage)
	}
}

func TestProjectionEveryRoleRecorded(t *testing.T) {
	// Контракт принимает все роли роя; каждая отправленная попытка с usage
	// входит в проекцию одним обращением.
	roles := []string{"planner", "test_author", "candidate", "critic", "judge",
		"probe_author", "repair", "escalation", "reviewers"}
	l := NewAttemptLedger()
	attempts := make([]Attempt, 0, len(roles))
	for i, role := range roles {
		a := l.Plan("owner-"+role, role, "m", BandFree)
		l.ConfirmSent(a)
		l.Observe(a, Observation{EventID: "ev-" + role, Version: 1, Semantics: UsageDelta,
			Usage: UsageFields{InputTokens: intptr(i + 1), OutputTokens: intptr(1)}})
		attempts = append(attempts, a)
	}
	p := l.Project()
	if p.Calls != len(roles) {
		t.Errorf("обращений %d, нужно %d", p.Calls, len(roles))
	}
	total := 0
	for i := range roles {
		total += i + 1
	}
	if p.TotalInputTokens != total || p.OutputTokens != len(roles) {
		t.Errorf("сумма ролей: %+v, нужно вход %d и выход %d", p, total, len(roles))
	}
	for i, a := range attempts {
		if a.Role != roles[i] {
			t.Errorf("роль попытки %q не сохранена", roles[i])
		}
	}
}

func TestUsagePresence(t *testing.T) {
	for _, tt := range []struct {
		name   string
		fields UsageFields
		want   Completeness
	}{
		{"zero", UsageFields{InputTokens: intptr(0), OutputTokens: intptr(0)}, CompletenessComplete},
		{"missing", UsageFields{}, CompletenessUnknown},
		{"partial", UsageFields{InputTokens: intptr(0)}, CompletenessPartial},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := NewAttemptLedger()
			a := l.Plan("o", "r", "m", BandFree)
			l.ConfirmSent(a)
			l.Observe(a, Observation{Usage: tt.fields})
			l.Finish(a)
			if p := l.Project(); p.Completeness != tt.want {
				t.Fatal(p)
			}
		})
	}
}

func TestInterruptedJournalAndWriteFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	store := NewAttemptJournal(path)
	d := NewDurableLedger(store, nil)
	a := d.Plan("a", "role", "m", BandFree)
	d.ConfirmSent(a)
	d.Observe(a, Observation{EventID: "one", Usage: UsageFields{InputTokens: intptr(17)}})
	for range 2 {
		d = NewDurableLedger(store, nil)
		d.Recover()
		if p := d.Project(); p.Calls != 1 || p.TotalInputTokens != 17 || p.Partial[GapInterrupted] != 1 {
			t.Fatal(p)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	d.OnSaved = func(Record) { t.Error("published failed write") }
	d.Plan("a", "role", "m", BandPaid)
	if d.WriteError() == nil {
		t.Fatal("write failure missing")
	}
}

func TestCLISummaryOverlap(t *testing.T) {
	for _, tc := range []struct {
		total, want int
		conflict    bool
	}{{9, 9, false}, {12, 12, false}, {5, 9, true}} {
		l := NewAttemptLedger()
		a := l.Plan("a", "role", "m", BandPaid)
		l.ConfirmSent(a)
		for _, id := range []string{"first", "first", "next", "third"} {
			l.Observe(a, Observation{Reply: id, EventID: id, Inexact: true, Usage: ClaudeFields([]byte(`{"usage":{"input_tokens":3,"output_tokens":0}}`))})
		}
		l.Observe(a, Observation{EventID: "final", Summary: true, Semantics: UsageSnapshot, Usage: UsageFields{InputTokens: &tc.total}})
		l.Finish(a)
		if p := l.Project(); p.TotalInputTokens != tc.want || p.Calls != 3 || p.CountersExact || (p.Gaps["overlap"] > 0) != tc.conflict {
			t.Fatal(p)
		}
	}
}

func TestOpaqueCLIUsage(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "client")
	for _, tc := range []struct {
		name, raw string
		input     int
		status    Completeness
	}{
		{"zero", `{"usage":{"input_tokens":0,"output_tokens":0}}`, 0, CompletenessComplete},
		{"partial", `{"usage":{"input_tokens":7}}`, 7, CompletenessPartial},
		{"empty", `{"result":"ok"}`, 0, CompletenessUnknown},
		{"bad content", `{"result":{},"usage":{"input_tokens":3,"cache_creation_input_tokens":4,"output_tokens":9}}`, 7, CompletenessPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' '"+tc.raw+"'\n"), 0700); err != nil {
				t.Fatal(err)
			}
			l := NewAttemptLedger()
			req := ExecRequest{WorkDir: dir, UsageSink: l, Profile: config.Profile{Kind: config.KindClaudeSub, Lane: config.LanePaid}}
			if _, err := NewCLIExecutor(bin).Run(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			p := l.Project()
			if p.TotalInputTokens != tc.input || p.Completeness != tc.status || p.CountersExact || p.Limitations[GapOpaqueCLI] != 1 {
				t.Fatal(p)
			}
		})
	}
}
