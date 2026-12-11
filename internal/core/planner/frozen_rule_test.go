package planner

import (
	"strings"
	"testing"
)

// candidate-guardrails: планировщик не просит править замороженные тесты.
func TestPlannerPromptFrozenRule(t *testing.T) {
	for name, in := range map[string]PromptInput{
		"первая попытка":   {Request: "Add Merge"},
		"есть gate_cmd":    {Request: "Add Merge", ConfigGateCmd: "make check"},
		"после отклонения": {Request: "Add Merge", PrevErrors: []string{"class: unknown"}},
	} {
		p := BuildPrompt(in)
		i, j := strings.Index(p, "Task text rules:\n"), strings.Index(p, "Journal history")
		if i < 0 || j < i {
			t.Errorf("%s: раздела «Task text rules» нет или он стоит после истории:\n%s", name, p)
			continue
		}
		for _, want := range []string{"*_test.go", "testdata", "frozen", "never ask to edit or extend them", "ask for a new *_test.go file"} {
			if !strings.Contains(p[i:j], want) {
				t.Errorf("%s: в разделе нет %q:\n%s", name, want, p[i:j])
			}
		}
	}
}
