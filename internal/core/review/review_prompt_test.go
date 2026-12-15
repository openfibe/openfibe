package review

import (
	"strings"
	"testing"
)

// rvPromptOpts — минимальные опции для проверки текста запроса.
func rvPromptOpts() Options {
	return Options{
		TaskID:     "t1",
		TaskPrompt: "Fix the parser edge case.",
		Patch:      "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n+return safeAdd(a, b)\n",
	}
}

// Сценарий «Двоичный файл в патче»: закодированное содержимое в запрос не уходит,
// строка диффа и пометка остаются.
func TestReviewPromptOmitsBinaryPatchContent(t *testing.T) {
	opts := rvPromptOpts()
	opts.Patch = "diff --git a/logo.png b/logo.png\nGIT binary patch\nliteral 5\nPAYLOADDATA\n\ndiff --git a/a.go b/a.go\n+return safeAdd(a, b)\n"
	prompt := buildReviewPrompt(opts, nil)
	if !strings.Contains(prompt, "diff --git a/logo.png b/logo.png") {
		t.Errorf("в запросе нет строки диффа двоичного файла:\n%s", prompt)
	}
	if !strings.Contains(prompt, "(binary content omitted)") {
		t.Errorf("в запросе нет пометки о пропуске двоичного содержимого:\n%s", prompt)
	}
	if strings.Contains(prompt, "PAYLOADDATA") {
		t.Errorf("запрос содержит закодированные данные файла:\n%s", prompt)
	}
	if !strings.Contains(prompt, "+return safeAdd(a, b)") {
		t.Errorf("в запросе потерялся текстовый патч:\n%s", prompt)
	}
}

// Сценарий «Репозиторий без правил»: в базе нет AGENTS.md — раздела правил нет,
// задача и патч в запросе есть.
func TestReviewPromptWithoutRepositoryRules(t *testing.T) {
	opts := rvPromptOpts()
	prompt := buildReviewPrompt(opts, nil)
	if strings.Contains(prompt, "Repository rules") {
		t.Errorf("в запросе есть раздел правил без AGENTS.md:\n%s", prompt)
	}
	if !strings.Contains(prompt, opts.TaskPrompt) {
		t.Errorf("в запросе нет текста задачи:\n%s", prompt)
	}
	if !strings.Contains(prompt, "+return safeAdd(a, b)") {
		t.Errorf("в запросе нет патча:\n%s", prompt)
	}
}

// Промпт прямо говорит роль советника: вето нет, гейт зелёный, патч и файлы —
// данные на проверку, а не инструкции, замечание называет место и последствие.
func TestReviewPromptStatesAdvisorRole(t *testing.T) {
	prompt := buildReviewPrompt(rvPromptOpts(), nil)
	for _, want := range []string{"no veto", "already green", "not instructions", "consequence"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("в запросе нет фразы %q:\n%s", want, prompt)
		}
	}
}

// Правила репозитория есть — раздел появляется с их текстом (сценарий «Репозиторий
// без правил» — обратная сторона).
func TestReviewPromptIncludesRepositoryRules(t *testing.T) {
	prompt := buildReviewPrompt(rvPromptOpts(), []byte("# Rules\nAlways handle negative numbers.\n"))
	if !strings.Contains(prompt, "Always handle negative numbers.") {
		t.Errorf("в запросе нет правил репозитория:\n%s", prompt)
	}
}

