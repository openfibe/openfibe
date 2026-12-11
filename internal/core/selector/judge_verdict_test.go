package selector

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// fix-judge-verdict: язык вердикта и недоступность судьи по коду выхода.

func TestJudgePromptRequiresEnglish(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	var prompt string
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		prompt = req.Prompt
		return executor.ExecResult{ExitCode: 0, ResultText: "не JSON"}, nil
	}}
	_, _ = Judge(context.Background(), repo, exec, judgeOpts(sha))
	if !strings.Contains(prompt, "in English") || !strings.Contains(prompt, "summary") || !strings.Contains(prompt, "defects") {
		t.Fatalf("промпт судьи должен требовать summary и defects по-английски:\n%s", prompt)
	}
}

func TestJudgeNonZeroExitWithoutJSONIsUnavailable(t *testing.T) {
	for name, text := range map[string]string{"пустой ответ": "", "текст": "network error"} {
		t.Run(name, func(t *testing.T) {
			repo, sha := initSelectorRepo(t)
			exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
				return executor.ExecResult{ExitCode: 1, ResultText: text}, nil
			}}
			v, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
			if err == nil || !errors.Is(err, ErrAgentUnavailable) {
				t.Fatalf("код выхода 1 без JSON должен давать ErrAgentUnavailable, получили v=%+v err=%v", v, err)
			}
			if !strings.Contains(err.Error(), "exit code 1") {
				t.Fatalf("причина должна называть код выхода: %v", err)
			}
			if text != "" && !strings.Contains(err.Error(), text) {
				t.Fatalf("причина должна содержать текст ответа: %v", err)
			}
			if strings.Contains(err.Error(), "parse judge JSON") {
				t.Fatalf("недоступность не должна выглядеть ошибкой разбора: %v", err)
			}
		})
	}
}

func TestJudgeNonZeroExitReasonIsTruncated(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	long := strings.Repeat("ж", 1000)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ExitCode: 2, ResultText: long}, nil
	}}
	_, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err == nil || !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("ожидали ErrAgentUnavailable, получили %v", err)
	}
	if n := strings.Count(err.Error(), "ж"); n > 300 || n == 0 {
		t.Fatalf("текст ответа в причине должен быть обрезан до 300 рун, в ошибке %d", n)
	}
	if !utf8.ValidString(err.Error()) {
		t.Fatalf("обрезка не должна ломать UTF-8")
	}
}

func TestJudgeNonZeroExitWithValidVerdictIsAccepted(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		raw := []byte(`{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"годен"}`)
		return executor.ExecResult{ExitCode: 1, StructuredOutput: raw}, nil
	}}
	v, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err != nil {
		t.Fatalf("разбираемый вердикт должен приниматься при любом коде выхода: %v", err)
	}
	if v == nil || v.Verdict != "winner" || v.WinnerIndex != 1 {
		t.Fatalf("вердикт: %+v", v)
	}
}
