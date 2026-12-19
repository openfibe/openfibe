package executor

// Правки по ревью complete-token-accounting: все причины неполноты попытки
// видны, расхождение итога CLI не затирает исходную причину; повтор снимка
// одного ответа не удваивает расход.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

func TestAllAttemptReasonsKept(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", BandPaid)
	l.ConfirmSent(a)
	l.Observe(a, Observation{Reply: "r1", EventID: "r1", Inexact: true, Usage: UsageFields{InputTokens: intptr(9), OutputTokens: intptr(2)}})
	l.Observe(a, Observation{EventID: "final", Summary: true, Semantics: UsageSnapshot, Usage: UsageFields{InputTokens: intptr(5)}})
	l.NoteGap(a, GapAPIError)
	l.NoteGap(a, GapStreamBroken)
	l.Finish(a)
	p := l.Project()
	for _, g := range []Gap{GapAPIError, GapStreamBroken, "overlap"} {
		if p.Gaps[g] != 1 || p.Partial[g] != 1 {
			t.Errorf("причина %q: gaps %v, partial %v", g, p.Gaps, p.Partial)
		}
	}
	if p.TotalInputTokens != 9 {
		t.Errorf("вход %d, нужно 9", p.TotalInputTokens)
	}
}

func TestRepeatedReplySnapshotCountedOnce(t *testing.T) {
	l := NewAttemptLedger()
	a := l.Plan("summary-1", "compaction", "m", BandPaid)
	l.ConfirmSent(a)
	for i, in := range []int{80, 84} {
		l.Observe(a, Observation{Reply: "item", EventID: string(rune('a' + i)), Version: i + 1, Semantics: UsageSnapshot, Inexact: true,
			Usage: UsageFields{InputTokens: intptr(in), OutputTokens: intptr(1)}})
	}
	l.Finish(a)
	if p := l.Project(); p.Calls != 1 || p.TotalInputTokens != 84 || p.OutputTokens != 1 {
		t.Errorf("проекция: %+v", p)
	}
}

// Неразобранный result CLI не обнуляет оплаченные токены в итоге исполнителя.
func TestCLIUnparsedResultKeepsTokens(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "client")
	raw := `{"result":{},"usage":{"input_tokens":3,"cache_creation_input_tokens":4,"output_tokens":9}}`
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s' '"+raw+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	l := NewAttemptLedger()
	res, err := NewCLIExecutor(bin).Run(context.Background(), ExecRequest{WorkDir: dir, UsageSink: l,
		Profile: config.Profile{Name: "quality", Model: "opus", Kind: config.KindClaudeSub, Lane: config.LanePaid}})
	if err != nil {
		t.Fatal(err)
	}
	p := l.Project()
	if res.InputTokens != 7 || res.OutputTokens != 9 || res.InputTokens != p.TotalInputTokens {
		t.Fatalf("итог %d/%d, журнал %d/%d", res.InputTokens, res.OutputTokens, p.TotalInputTokens, p.OutputTokens)
	}
	if g := l.Groups(); len(g) != 1 || g[0].Model != "quality" {
		t.Fatalf("ключ модели: %+v", g)
	}
}

// Ключ модели — имя профиля, как в истории чата; без имени — id модели.
func TestAttemptModelKey(t *testing.T) {
	if got := AttemptModel(config.Profile{Name: "quality", Model: "opus"}); got != "quality" {
		t.Fatalf("ключ %q", got)
	}
	if got := AttemptModel(config.Profile{Model: "opus"}); got != "opus" {
		t.Fatalf("ключ без имени %q", got)
	}
}
