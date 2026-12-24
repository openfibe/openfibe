package chat

import (
	"slices"
	"testing"
	"time"
)

func TestOverviewDoesNotWaitForDialog(t *testing.T) {
	t.Parallel()
	d := &dialog{id: "waiting"}
	s := &Service{dialogs: map[string]*dialog{d.id: d, "idle": {id: "idle"}}}
	d.mu.Lock()
	result := make(chan []string, 1)
	go func() { result <- s.ActiveSessions() }()
	select {
	case ids := <-result:
		d.mu.Unlock()
		if !slices.Equal(ids, []string{d.id}) {
			t.Fatal(ids)
		}
	case <-time.After(2 * time.Second):
		d.mu.Unlock()
		t.Fatal("overview waited for the dialog while holding the source lock")
	}
	if ids := s.ActiveSessions(); len(ids) != 0 {
		t.Fatal(ids)
	}
}

// DialogLocked проверяет, что подготовка копии уже вошла в диалог.
func (s *Service) DialogLocked(id string) bool {
	s.mu.Lock()
	d := s.dialogs[id]
	s.mu.Unlock()
	if d == nil {
		return false
	}
	if !d.mu.TryLock() {
		return true
	}
	d.mu.Unlock()
	return false
}
