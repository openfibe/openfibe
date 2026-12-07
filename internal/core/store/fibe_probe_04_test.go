package store_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/store"
)

// Зонд: повторная запись того же run_id меняет executor; пустой — cli;
// сортировка ячеек: сначала local_model, затем executor; JSON-тег executor.
func TestProbeExecutorUpdateAndSort(t *testing.T) {
	ctx := context.Background()
	j := store.New(filepath.Join(t.TempDir(), "d", "j.db"))
	mk := func(id, model, ex string) store.Entry {
		return store.Entry{RunID: id, Repo: "/r", Class: "bugfix", Workflow: "best_of_n",
			LocalModel: model, Executor: ex, FinalStatus: "READY_FOR_REVIEW"}
	}
	for _, e := range []store.Entry{
		mk("a", "B", "cli"), mk("b", "A", "native"), mk("c", "A", ""), mk("d", "B", "native"),
	} {
		if err := j.Upsert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// перезапись: d становится cli
	if err := j.Upsert(ctx, mk("d", "B", "cli")); err != nil {
		t.Fatal(err)
	}
	cs, err := j.Stats(ctx, "", 1)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range cs {
		got = append(got, c.LocalModel+"/"+c.Executor)
	}
	want := "A/cli,A/native,B/cli"
	if strings.Join(got, ",") != want {
		t.Fatalf("ячейки %v, ожидали %s", got, want)
	}
	if cs[2].N != 2 {
		t.Fatalf("B/cli N=%d, ожидали 2", cs[2].N)
	}
	raw, _ := json.Marshal(cs[1])
	if !strings.Contains(string(raw), `"executor":"native"`) {
		t.Fatalf("JSON ячейки: %s", raw)
	}
	es, _ := j.Entries(ctx, "")
	raw, _ = json.Marshal(es[0])
	if !strings.Contains(string(raw), `"executor":`) {
		t.Fatalf("JSON строки: %s", raw)
	}
}
