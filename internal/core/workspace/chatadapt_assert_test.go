package workspace

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// chat.Service удовлетворяет интерфейсам workspace.
var _ ActiveTurns = (*chat.Service)(nil)
var _ CopyLocks = (*chat.Service)(nil)

func chatadaptStore(t *testing.T) *history.Store {
	t.Helper()
	st, err := history.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"), nil)
	if err != nil {
		t.Fatalf("open history: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func chatadaptSession(t *testing.T, st *history.Store, repo string) history.Session {
	t.Helper()
	x, err := st.CreateSession(context.Background(), history.Session{Repo: repo})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	return x
}

// Адаптер сессий возвращает сессии всех проектов с id, репозиторием и временем.
func TestHistorySessionsListsAllRepos(t *testing.T) {
	ctx := context.Background()
	st := chatadaptStore(t)
	a := chatadaptSession(t, st, "/repo-a")
	b := chatadaptSession(t, st, "/repo-b")

	got, err := HistorySessions(st).ListSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sessions = %+v, want 2 sessions", got)
	}
	byID := make(map[string]Session, len(got))
	for _, x := range got {
		byID[x.ID] = x
	}
	for _, want := range []history.Session{a, b} {
		x, ok := byID[want.ID]
		if !ok {
			t.Fatalf("session %s is missing from %+v", want.ID, got)
		}
		if x.Repo != want.Repo {
			t.Errorf("session %s repo = %q, want %q", want.ID, x.Repo, want.Repo)
		}
		if x.UpdatedAt.IsZero() || !x.UpdatedAt.Equal(want.UpdatedAt) {
			t.Errorf("session %s updated at = %v, want %v", want.ID, x.UpdatedAt, want.UpdatedAt)
		}
	}
}

// Адаптер прогонов возвращает id, сессию, задачу и состояние строкой.
func TestHistoryRunsListsRuns(t *testing.T) {
	ctx := context.Background()
	st := chatadaptStore(t)
	x := chatadaptSession(t, st, "/repo-a")

	first, err := st.AddRun(ctx, history.Run{SessionID: x.ID, Task: "first", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.AddRun(ctx, history.Run{SessionID: x.ID, Task: "second", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	first.State, first.TaskID = history.RunFinished, "task-1"
	if err := st.UpdateRun(ctx, first); err != nil {
		t.Fatal(err)
	}
	second.State, second.TaskID = history.RunRunning, "task-2"
	if err := st.UpdateRun(ctx, second); err != nil {
		t.Fatal(err)
	}

	got, err := HistoryRuns(st).ListRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("runs = %+v, want 2 runs", got)
	}
	want := []Run{
		{ID: first.ID, SessionID: x.ID, TaskID: "task-1", State: string(history.RunFinished)},
		{ID: second.ID, SessionID: x.ID, TaskID: "task-2", State: string(history.RunRunning)},
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("run %d = %+v, want %+v", i, got[i], w)
		}
	}
}
