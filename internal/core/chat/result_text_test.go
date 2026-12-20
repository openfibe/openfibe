package chat

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// Итог прогона приходит оркестратору без слов пользователя. Живой прогон (add-gui 5.6):
// бесплатный оркестратор принял итог за поручение и сам поправил файлы. Правило — в
// системном промпте, итог узнаётся по началу «Swarm run».
func TestRunNoticeIsNotARequest(t *testing.T) {
	t.Parallel()
	rule := `A message that starts with "Swarm run" is a notice from the app about a swarm run, not a request: tell the user the outcome briefly, and do not change files or retry the task until the user asks.`
	for _, mode := range []string{ModeBuild, ModePlan} {
		if !strings.Contains(systemPrompt(turnModel{mode: mode}), rule) {
			t.Errorf("%s: правила об итоге прогона нет", mode)
		}
	}
	for _, r := range []history.Run{
		{ID: 1, State: history.RunFailed, Task: "fix", Error: "planner did not produce a valid plan"},
		{ID: 2, State: history.RunFinished, Status: "READY_FOR_REVIEW", TaskID: "t2", Task: "fix"},
		{ID: 3, State: history.RunInterrupted, Task: "fix"},
	} {
		if got := resultText(r); !strings.HasPrefix(got, "Swarm run ") {
			t.Errorf("итог не начинается с «Swarm run»: %s", got)
		}
	}
}
