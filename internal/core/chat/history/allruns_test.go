package history_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Все прогоны всех сессий возвращаются по порядку id.
func TestAllRunsAcrossSessionsOrderedByID(t *testing.T) {
	ctx := context.Background()
	s := hstStore(t)
	a := hstSession(t, s, history.Session{Repo: "/repo-a"})
	b := hstSession(t, s, history.Session{Repo: "/repo-b"})

	first, err := s.AddRun(ctx, history.Run{SessionID: a.ID, Task: "first-a", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddRun(ctx, history.Run{SessionID: b.ID, Task: "only-b", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	third, err := s.AddRun(ctx, history.Run{SessionID: a.ID, Task: "second-a", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}

	setState := func(r history.Run, state history.RunState, taskID string) history.Run {
		r.State, r.TaskID = state, taskID
		if err := s.UpdateRun(ctx, r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	first = setState(first, history.RunFinished, "task-a1")
	second = setState(second, history.RunRunning, "task-b1")
	third = setState(third, history.RunQueued, "task-a2")

	got, err := s.AllRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("all runs = %+v, want 3 runs", got)
	}
	want := []history.Run{first, second, third}
	for i, w := range want {
		if got[i].ID != w.ID || got[i].SessionID != w.SessionID || got[i].TaskID != w.TaskID || got[i].State != w.State {
			t.Errorf("run %d = %+v, want id %d, session %s, task %s, state %s", i, got[i], w.ID, w.SessionID, w.TaskID, w.State)
		}
		if i > 0 && got[i].ID <= got[i-1].ID {
			t.Errorf("runs are not ordered by id: %+v", got)
		}
	}
}

// Без прогонов список пуст.
func TestAllRunsEmpty(t *testing.T) {
	s := hstStore(t)
	got, err := s.AllRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("all runs = %+v, want none", got)
	}
}
