package run

// Правки по ревью complete-token-accounting: новая задача с прежним TaskID
// не наследует расход прошлой попытки, а продолжение (fibe select, прогон
// fibe do после планировщика) — наследует.

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

func TestSameTaskIDStartsFreshJournal(t *testing.T) {
	dir := t.TempDir()
	first := newEmitter(nil, "task")
	first.journal(dir)
	attemptSink(first.usageSink(), "candidate-1", "candidate", "m", executor.BandFree, 7, 2, false, false)

	cont := newEmitter(nil, "task")
	cont.journal(dir)
	if _, d := cont.snapshotUsage(); d == nil || d.Total.Calls != 1 {
		t.Fatalf("продолжение потеряло расход: %+v", d)
	}

	fresh := newEmitter(nil, "task")
	fresh.freshJournal(dir)
	if _, d := fresh.snapshotUsage(); d != nil {
		t.Fatalf("новая задача унаследовала расход: %+v", d.Total)
	}
	if len(fresh.usageErrors) != 0 {
		t.Fatalf("ошибки журнала: %v", fresh.usageErrors)
	}
}
