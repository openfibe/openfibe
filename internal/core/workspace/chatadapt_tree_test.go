package workspace

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Сеанс со своей копией чата привязан к каталогу копии, без копии — к проекту;
// удалённая копия больше не рабочая.
func TestHistorySessionsUsesChatCopy(t *testing.T) {
	ctx := context.Background()
	st := chatadaptStore(t)
	own := chatadaptSession(t, st, "/repo-a")
	plain := chatadaptSession(t, st, "/repo-a")
	gone := chatadaptSession(t, st, "/repo-a")

	if _, err := st.ReserveTree(ctx, history.Tree{ID: own.ID, Path: "/copies/a1"}); err != nil {
		t.Fatal(err)
	}
	g, err := st.ReserveTree(ctx, history.Tree{ID: gone.ID, Path: "/copies/a2"})
	if err != nil {
		t.Fatal(err)
	}
	g.State = "removed"
	if _, err := st.SaveTree(ctx, g); err != nil {
		t.Fatal(err)
	}

	got, err := HistorySessions(st).ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	repo := map[string]string{}
	for _, x := range got {
		repo[x.ID] = x.Repo
	}
	if repo[own.ID] != "/copies/a1" {
		t.Errorf("session with a copy: repo = %q, want /copies/a1", repo[own.ID])
	}
	if repo[plain.ID] != "/repo-a" {
		t.Errorf("session without a copy: repo = %q, want /repo-a", repo[plain.ID])
	}
	if repo[gone.ID] != "/repo-a" {
		t.Errorf("session with a removed copy: repo = %q, want /repo-a", repo[gone.ID])
	}
}
