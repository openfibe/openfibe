package selector

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// Замороженный тест change'а own-git-config: патч несёт двоичные файлы целиком, но
// в платный запрос судье их содержимое не уходит (design §1).
func TestJudgePromptOmitsBinaryContent(t *testing.T) {
	patch := "diff --git a/l.png b/l.png\nGIT binary patch\nliteral 5\nMcmZPAYLOAD\n\ndiff --git a/a.go b/a.go\n+var x = 1\n"
	prompt := buildJudgePrompt(JudgeOptions{TaskPrompt: "задача", Groups: []UniqueGroup{{Label: "A", Representative: swarm.CandidateResult{Index: 1, Patch: patch}}}}, t.TempDir())
	if strings.Contains(prompt, "PAYLOAD") {
		t.Error("в запросе содержимое двоичного файла")
	}
	if !strings.Contains(prompt, "a/l.png") || !strings.Contains(prompt, "+var x = 1") {
		t.Errorf("потерян заголовок или текстовая часть:\n%s", prompt)
	}
}
