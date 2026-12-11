package selector

import (
	"context"
	"strings"
	"testing"
	"unicode"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Спека message-language, сценарий «Промпт судьи»: на английской задаче кириллицы в промпте нет.
// Заодно закреплён заголовок матрицы зондов: тесты run проверяют его отсутствие.
func TestEnglishJudgePrompt(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	for _, withProbes := range []bool{false, true} {
		opts := judgeOpts(sha)
		opts.TaskPrompt = "Fix Clamp"
		if withProbes {
			opts.Probes = &ProbeMatrix{
				FileNames: []string{"fibe_probe_01_test.go"},
				Results:   map[string]map[int]string{"fibe_probe_01_test.go": {1: "pass"}},
			}
		}
		var prompt string
		exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			prompt = req.Prompt
			return executor.ExecResult{ResultText: "not JSON"}, nil
		}}
		_, _ = Judge(context.Background(), repo, exec, opts)
		if !strings.Contains(prompt, "Task:\nFix Clamp\n") || !strings.Contains(prompt, "Write `summary` and `defects` in English") {
			t.Fatalf("зонды=%v: неверный промпт судьи:\n%s", withProbes, prompt)
		}
		if got := strings.Contains(prompt, "probe tests"); got != withProbes {
			t.Fatalf("зонды=%v: заголовок матрицы зондов в промпте: %v\n%s", withProbes, got, prompt)
		}
		if i := strings.IndexFunc(prompt, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }); i >= 0 {
			t.Fatalf("зонды=%v: в промпте судьи кириллица: …%s", withProbes, prompt[i:min(i+80, len(prompt))])
		}
	}
}
