package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// add-native-skills: каталог скиллов и invoke_skill.

func skillSystem(t *testing.T, f *fakeModel) string {
	t.Helper()
	sys, ok := f.req(0)["system"].(string)
	if !ok {
		t.Fatalf("system не строка: %v", f.req(0)["system"])
	}
	return sys
}

func skillResultText(t *testing.T, tr map[string]any) string {
	t.Helper()
	b, err := json.Marshal(tr["content"])
	if err != nil {
		t.Fatal(err)
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s
	}
	return string(b)
}

func TestSkillCatalogInPrompt(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "go-style", Description: "Стиль кода Go", Body: "тело"}}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sys := skillSystem(t, f)
	for _, want := range []string{"## Скиллы", "go-style", "Стиль кода Go"} {
		if !strings.Contains(sys, want) {
			t.Fatalf("system без %q:\n%s", want, sys)
		}
	}
	if !hasName(reqToolNames(t, f.req(0)), "invoke_skill") {
		t.Fatal("нет инструмента invoke_skill")
	}
}

func TestSkillDescriptionTruncated(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "long", Description: strings.Repeat("д", 2000), Body: "тело"}}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sys := skillSystem(t, f)
	i := strings.Index(sys, "- long")
	if i < 0 {
		t.Fatalf("нет строки скилла long:\n%s", sys)
	}
	line, _, _ := strings.Cut(sys[i:], "\n")
	n := strings.Count(line, "д")
	if n > 1536 || n < 1500 {
		t.Fatalf("символов описания в system: %d", n)
	}
}

func TestNoSkillsNoCatalog(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	if _, err := testExecutor().Run(context.Background(), testRequest(t, srv)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if strings.Contains(skillSystem(t, f), "## Скиллы") || hasName(reqToolNames(t, f.req(0)), "invoke_skill") {
		t.Fatal("без каталога не должно быть раздела и invoke_skill")
	}
}

func TestInvokeSkill(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":"go-style"}`))),
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s2", "invoke_skill", `{"name":"go-style"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "go-style", Description: "Стиль", Body: "ОШИБКИ-ЧЕРЕЗ-W"}}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for i := 1; i <= 2; i++ {
		tr := lastResult(t, f.req(i))
		if e, _ := tr["is_error"].(bool); e || !strings.Contains(skillResultText(t, tr), "ОШИБКИ-ЧЕРЕЗ-W") {
			t.Fatalf("вызов %d: %v", i, tr)
		}
	}
	if len(res.SkillsInvoked) != 1 || res.SkillsInvoked[0] != "go-style" {
		t.Fatalf("SkillsInvoked: %v", res.SkillsInvoked)
	}
}

func TestInvokeUnknownSkill(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":"zz"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "go-style", Description: "Стиль", Body: "тело"}}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	tr := lastResult(t, f.req(1))
	if e, _ := tr["is_error"].(bool); !e || !strings.Contains(skillResultText(t, tr), "go-style") {
		t.Fatalf("ожидалась ошибка со списком имён: %v", tr)
	}
	if len(res.SkillsInvoked) != 0 {
		t.Fatalf("SkillsInvoked: %v", res.SkillsInvoked)
	}
}

func TestInvokeSkillBodyTruncated(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":"big"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "big", Body: strings.Repeat("я", 20000)}}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	text := skillResultText(t, lastResult(t, f.req(1)))
	i := strings.Index(text, "[скилл обрезан: ")
	if i < 0 || i > 32768+1 || !utf8.ValidString(text) {
		t.Fatalf("обрезка тела: позиция %d, корректный UTF-8 %v", i, utf8.ValidString(text))
	}
}

func TestInvokeSkillReadOnlyWithSchema(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "structured_output", `{"verdict":"winner"}`))))
	req := testRequest(t, srv)
	req.Mode = executor.ModeReadOnly
	req.JSONSchema = testVerdictSchema
	req.Skills = []executor.SkillRef{{Name: "go-style", Body: "тело"}}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	names := reqToolNames(t, f.req(0))
	if !hasName(names, "invoke_skill") || !hasName(names, "structured_output") {
		t.Fatalf("инструменты: %v", names)
	}
}

func TestInvokeSkillBadInput(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":5}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "go-style", Body: "тело"}}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	tr := lastResult(t, f.req(1))
	if e, _ := tr["is_error"].(bool); !e || !strings.Contains(skillResultText(t, tr), "некорректный вход invoke_skill") {
		t.Fatalf("ожидалась ошибка входа: %v", tr)
	}
	if len(res.SkillsInvoked) != 0 {
		t.Fatalf("SkillsInvoked: %v", res.SkillsInvoked)
	}
}

func TestSkillDescriptionMultilineAndEmpty(t *testing.T) {
	f, srv := newFakeModel(t, fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{
		{Name: "bare", Body: "тело"},
		{Name: "multi", Description: "строка1\nстрока2", Body: "тело"},
	}
	if _, err := testExecutor().Run(context.Background(), req); err != nil {
		t.Fatalf("Run: %v", err)
	}
	sys := skillSystem(t, f)
	if !strings.Contains(sys, "строка1 строка2") {
		t.Fatalf("многострочное описание не склеено:\n%s", sys)
	}
	if !strings.Contains(sys, "- bare") || strings.Contains(sys, "- bare:") {
		t.Fatalf("строка скилла без описания:\n%s", sys)
	}
}

func TestInvokeSkillEmptyBody(t *testing.T) {
	f, srv := newFakeModel(t,
		fakeOK(fakeMessage("tool_use", "", fakeToolUse("s1", "invoke_skill", `{"name":"empty"}`))),
		fakeOK(fakeMessage("end_turn", "", fakeText("ок"))),
	)
	req := testRequest(t, srv)
	req.Skills = []executor.SkillRef{{Name: "empty"}}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if e, _ := lastResult(t, f.req(1))["is_error"].(bool); e {
		t.Fatal("пустое тело не ошибка")
	}
	if len(res.SkillsInvoked) != 1 || res.SkillsInvoked[0] != "empty" {
		t.Fatalf("SkillsInvoked: %v", res.SkillsInvoked)
	}
}
