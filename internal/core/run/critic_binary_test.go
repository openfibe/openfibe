package run

import (
	"strings"
	"testing"
)

// Замороженный тест change'а own-git-config: содержимое двоичных файлов не уходит и критику.
func TestCriticPromptOmitsBinaryContent(t *testing.T) {
	prompt := advisoryCriticPrompt("diff --git a/l.png b/l.png\nGIT binary patch\nliteral 5\nMcmZPAYLOAD\n\ndiff --git a/a.go b/a.go\n+var x = 1\n")
	if strings.Contains(prompt, "PAYLOAD") || !strings.Contains(prompt, "+var x = 1") {
		t.Errorf("запрос критику:\n%s", prompt)
	}
}
