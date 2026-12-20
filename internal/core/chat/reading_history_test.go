package chat

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
)

func TestReadingHistoryStopped(t *testing.T) {
	t.Parallel()
	turns := []history.Turn{{Number: 1, Paid: true, State: history.TurnStopped}}
	for _, tc := range []struct {
		name, command string
		want          int
	}{
		{"read_file", "", 1}, {"grep", "", 1}, {"glob", "", 1},
		{"terminal", "cat file", 1}, {"terminal", "git status", 1},
		{"terminal", "go test ./...", 0}, {"terminal", "git commit", 0},
		{"terminal", `cat "file"`, 0}, {"terminal", `cat a\b`, 0},
		{"unknown", "cat file", 0},
	} {
		args := map[string]string{"command": tc.command, "path": "file", "pattern": "*"}
		call := mustJSON(map[string]any{"type": "tool_use", "id": "exec-1", "name": tc.name, "input": args})
		msg := history.Message{Turn: 1, Role: "assistant", Content: mustJSON([]json.RawMessage{textContentBlock("Checking"), call})}
		if got := usageOf(turns, []history.Message{msg}, nil, nil, nil).PaidReads; got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
}

func TestReadingConcurrentStarts(t *testing.T) {
	t.Parallel()
	var r turnRun
	r.model.profile.Lane = config.LanePaid
	r.model.scout.name = "local"
	var wg sync.WaitGroup
	notes := make(chan string, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			notes <- r.startReading(toolCall{Name: "grep"})
		}()
	}
	wg.Wait()
	close(notes)
	count := 0
	for note := range notes {
		if note != "" {
			count++
		}
	}
	if count != 8 {
		t.Fatalf("got %d notes", count)
	}
}
