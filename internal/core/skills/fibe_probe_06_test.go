package skills_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/skills"
)

// Зонд: StubBody заменяет вставки вне огороженных блоков (в том числе при
// ShellAllowed=true), внутри блоков оставляет как есть и не трогает остальное.
func TestProbeStubBody(t *testing.T) {
	body := "до !`echo 1` и !`ls -la`\n```\n!`keep`\n```\nпосле"
	for _, allowed := range []bool{false, true} {
		out := skills.StubBody(skills.Skill{Body: body, ShellAllowed: allowed})
		if strings.Contains(out, "echo 1") || strings.Contains(out, "ls -la") {
			t.Fatalf("allowed=%v: вставки не заменены: %q", allowed, out)
		}
		if strings.Count(out, skills.ShellStub) != 2 {
			t.Fatalf("allowed=%v: заглушек не 2: %q", allowed, out)
		}
		if !strings.Contains(out, "!`keep`") || !strings.HasPrefix(out, "до ") || !strings.HasSuffix(out, "после") {
			t.Fatalf("allowed=%v: лишние изменения: %q", allowed, out)
		}
	}
	if got := skills.StubBody(skills.Skill{Body: "без вставок"}); got != "без вставок" {
		t.Fatalf("%q", got)
	}
}
