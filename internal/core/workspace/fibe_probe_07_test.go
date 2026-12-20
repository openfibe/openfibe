package workspace_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/workspace"
)

// Адаптеры отдают сессии всех репозиториев и прогоны со строковым состоянием.
func TestProbeHistoryAdapters(t *testing.T) {
	ctx := context.Background()
	st, err := history.Open(ctx, filepath.Join(t.TempDir(), "s.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	sessions, runs := workspace.HistorySessions(st), workspace.HistoryRuns(st)
	if got, err := sessions.ListSessions(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty sessions = %v, %v", got, err)
	}
	if got, err := runs.ListRuns(ctx); err != nil || len(got) != 0 {
		t.Fatalf("empty runs = %v, %v", got, err)
	}

	a, err := st.CreateSession(ctx, history.Session{Repo: "/repo-a"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.CreateSession(ctx, history.Session{Repo: "/repo-b"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := st.AddRun(ctx, history.Run{SessionID: b.ID, Task: "x", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.TaskID = history.RunFinished, "task-1"
	if err := st.UpdateRun(ctx, r); err != nil {
		t.Fatal(err)
	}

	ss, err := sessions.ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]workspace.Session{}
	for _, s := range ss {
		byID[s.ID] = s
	}
	if len(ss) != 2 || byID[a.ID].Repo != "/repo-a" || byID[b.ID].Repo != "/repo-b" {
		t.Fatalf("sessions = %+v", ss)
	}
	for _, s := range ss {
		if s.UpdatedAt.IsZero() {
			t.Errorf("session %s has zero UpdatedAt", s.ID)
		}
	}
	rs, err := runs.ListRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 || rs[0].ID != r.ID || rs[0].SessionID != b.ID || rs[0].TaskID != "task-1" || rs[0].State != string(history.RunFinished) {
		t.Fatalf("runs = %+v", rs)
	}
}
