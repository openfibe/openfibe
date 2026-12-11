package native

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-native-skills (ревью a0e1dd8): граница 32 КиБ внутри трёхбайтового символа.
func TestInvokeSkillBodyTruncatedMidRune(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":"cjk"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "cjk", Body: strings.Repeat("日", 12000)}}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	got := skillResultText(t, lastResult(t, f.req(1)))
	want := strings.Repeat("日", 10922) + "\n[skill truncated: 32766 bytes of 36000]"
	if got != want {
		t.Fatalf("обрезка: длина %d, хвост %q", len(got), got[max(0, len(got)-60):])
	}
}
