package planner

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/store"
)

// add-journal-executor: строка ячейки истории с исполнителем.
func TestBuildPromptHistoryExecutor(t *testing.T) {
	in := PromptInput{
		Request: "x", Slider: "balanced", StandModel: "m", OptimalJobs: 1,
		History: []store.Cell{
			{Class: "bugfix", Workflow: "best_of_n", LocalModel: "M", Executor: "native", N: 12, Reliable: true, Statuses: map[string]int{}},
		},
	}
	if p := BuildPrompt(in); !strings.Contains(p, "bugfix/best_of_n/M/native") {
		t.Fatalf("строка ячейки без исполнителя:\n%s", p)
	}
}
