package history_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestHistoryRemovedCopy(t *testing.T) {
	ctx := context.Background()
	st := hstStore(t)
	create := func() history.Session {
		return hstSession(t, st, history.Session{Repo: "/project", Title: "same title"})
	}
	a, b := create(), create()
	tree, err := st.ReserveTree(ctx, history.Tree{ID: a.ID, Path: "/copy", Root: "/copy"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"preparing", "ready", "unavailable", "removed"} {
		tree.State = state
		tree, err = st.SaveTree(ctx, tree)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range []string{"", "same"} {
			rows, err := st.Sessions(ctx, a.Repo, query)
			if err != nil || len(rows) != 2 {
				t.Fatal(rows, err)
			}
			for _, row := range rows {
				if row.CopyRemoved != (row.ID == a.ID && state == "removed") {
					t.Fatalf("%s: %+v", state, row)
				}
			}
		}
	}
	fork, err := st.ForkSession(ctx, a.ID, 1<<40, history.Session{Repo: b.Repo, CopyRemoved: true})
	if err != nil || fork.CopyRemoved {
		t.Fatal(fork, err)
	}
}
