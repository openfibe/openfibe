package store_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/store"
)

// Зонд: порядок ячеек Stats — по Classes, пустой класс, затем неизвестные; Reliable на границе.
func TestProbeStatsOrderAndReliable(t *testing.T) {
	ctx := context.Background()
	j := store.New(filepath.Join(t.TempDir(), "j.db"))
	t0 := time.Now().UTC()
	rows := []store.Entry{
		{RunID: "1", Class: "zzz", Workflow: "w", FinalStatus: "DONE"},
		{RunID: "2", Class: "", Workflow: "w", FinalStatus: "DONE"},
		{RunID: "3", Class: "test", Workflow: "w", LocalModel: "m", FinalStatus: "DONE", PaidCalls: 1, WallSec: 2, UsedRepair: true},
		{RunID: "4", Class: "test", Workflow: "w", LocalModel: "m", FinalStatus: "NEEDS_HUMAN", PaidCalls: 2, WallSec: 4, UsedEscalate: true, JudgeRejectedGreen: true},
		{RunID: "5", Class: "bugfix", Workflow: "w2", FinalStatus: "DONE"},
		{RunID: "6", Class: "bugfix", Workflow: "w1", LocalModel: "b", FinalStatus: "DONE"},
		{RunID: "7", Class: "bugfix", Workflow: "w1", LocalModel: "a", FinalStatus: "DONE"},
		{RunID: "8", Class: "aaa", Workflow: "w", FinalStatus: "DONE"},
	}
	for _, e := range rows {
		e.Repo = "/r"
		e.StartedAt = t0
		if err := j.Upsert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	cells, err := j.Stats(ctx, "/r", 2)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cells {
		got = append(got, c.Class+"/"+c.Workflow+"/"+c.LocalModel)
	}
	want := []string{"bugfix/w1/a", "bugfix/w1/b", "bugfix/w2/", "test/w/m", "/w/", "aaa/w/", "zzz/w/"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	c := cells[3]
	if c.N != 2 || !c.Reliable || c.Repairs != 1 || c.Escalations != 1 || c.JudgeRejectedGreen != 1 {
		t.Fatalf("%+v", c)
	}
	if c.AvgPaidCalls != 1.5 || c.AvgWallSec != 3 || c.Statuses["DONE"] != 1 || c.Statuses["NEEDS_HUMAN"] != 1 || len(c.Statuses) != 2 {
		t.Fatalf("%+v", c)
	}
	if cells[0].Reliable {
		t.Fatal("N=1 < minN=2")
	}
}

func TestProbeValidateClassAndMinN(t *testing.T) {
	for _, c := range append([]string{""}, store.Classes...) {
		if err := store.ValidateClass(c); err != nil {
			t.Fatalf("%q: %v", c, err)
		}
	}
	if err := store.ValidateClass("Bugfix"); err == nil {
		t.Fatal("регистр важен")
	}
	if store.ResolveMinN(0) != 10 || store.ResolveMinN(-1) != 10 || store.ResolveMinN(3) != 3 {
		t.Fatal("ResolveMinN")
	}
}
