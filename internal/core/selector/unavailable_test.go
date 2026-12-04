package selector

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

const weeklyLimitText = "You've hit your weekly limit · resets Dec 7, 9am"

func unavailableGroups() []UniqueGroup {
	return []UniqueGroup{
		{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: "diff --git a/calc.go b/calc.go\n+return x\n"}, MemberIndices: []int{1}},
	}
}

func judgeOpts(frozen string) JudgeOptions {
	return JudgeOptions{
		TaskID:       "unavail",
		TaskPrompt:   "Почини Clamp",
		FrozenBase:   frozen,
		AuthorFamily: "qwen",
		JudgeProfile: config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid},
		Groups:       unavailableGroups(),
		Timeout:      time.Minute,
	}
}

func TestJudgeRateLimitIsAgentUnavailable(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ExitCode: 1, IsError: true, ResultText: weeklyLimitText}, nil
	}}

	v, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err == nil {
		t.Fatalf("ожидали ошибку недоступности судьи, получили вердикт %+v", v)
	}
	if !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("ошибка должна оборачивать ErrAgentUnavailable: %v", err)
	}
	if !strings.Contains(err.Error(), "weekly limit") {
		t.Fatalf("текст ошибки должен содержать причину отказа: %v", err)
	}
	if strings.Contains(err.Error(), "invalid character") {
		t.Fatalf("текст отказа не должен разбираться как JSON: %v", err)
	}
	if v != nil {
		t.Fatalf("при недоступности судьи вердикт должен быть nil, получили %+v", v)
	}
}

func TestJudgeTimeoutIsAgentUnavailable(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{TimedOut: true, ExitCode: -1}, nil
	}}

	_, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err == nil || !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("таймаут судьи должен давать ErrAgentUnavailable, получили %v", err)
	}
}

func TestJudgeMalformedAnswerIsNotUnavailable(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"}, nil
	}}

	_, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err == nil {
		t.Fatalf("некорректный ответ доступного судьи должен оставаться ошибкой")
	}
	if errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("некорректный ответ без флага ошибки не должен считаться недоступностью: %v", err)
	}
}

func TestRunBlindProbesRateLimitIsAgentUnavailable(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		// Даже если агент успел что-то записать, отказ должен распознаваться до сбора зондов.
		_ = os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"), []byte("package demo\n"), 0o644)
		return executor.ExecResult{ExitCode: 1, IsError: true, ResultText: weeklyLimitText}, nil
	}}

	pm, err := RunBlindProbes(context.Background(), repo, exec, ProbeOptions{
		TaskID:       "unavail-probes",
		TaskPrompt:   "Почини Clamp",
		FrozenBase:   sha,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid},
		Groups:       unavailableGroups(),
		Timeout:      time.Minute,
		GateTimeout:  30 * time.Second,
	})
	if err == nil || !errors.Is(err, ErrAgentUnavailable) {
		t.Fatalf("отказ probe_author должен давать ErrAgentUnavailable, получили err=%v pm=%+v", err, pm)
	}
	if !strings.Contains(err.Error(), "weekly limit") {
		t.Fatalf("текст ошибки должен содержать причину отказа: %v", err)
	}
	if pm != nil {
		t.Fatalf("при отказе probe_author матрица должна быть nil, получили %+v", pm)
	}
}
