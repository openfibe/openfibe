package review

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// Исполнитель получает модель, которую назвал сервер: в профиле стенда её обычно нет.
func TestReviewStandModelReachesExecutor(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	prober := &rvStubProber{results: map[string]*stand.ProbeResult{"second": {ModelID: "llama-x", Family: "llama"}}}
	exec := &rvStubExec{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) { return rvApprove(), nil }}
	Run(context.Background(), repo, exec, prober, rvOpts(base, rvProfile("second", config.KindLocalStand, "", config.LaneFree)))
	reqs := exec.requests()
	if len(reqs) != 1 || reqs[0].Profile.Model != "llama-x" || reqs[0].Profile.Family != "llama" {
		t.Fatalf("запрос должен нести активную модель сервера: %+v", reqs)
	}
}

// Ответ, который успел прийти к моменту отмены, не теряется.
func TestReviewAnswerSurvivesLateCancel(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	exec := &rvStubExec{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		cancel()
		return rvApprove(), nil
	}}
	got := Run(ctx, repo, exec, nil, rvOpts(base, rvProfile("glm", config.KindAPI, "glm", config.LaneFree)))
	if got[0].State != StateDone || got[0].Verdict != VerdictApprove {
		t.Fatalf("ожидали done: %+v", got[0])
	}
}

// Ненулевой код выхода без разобранного ответа — сбой с кодом, а не замечание.
func TestReviewNonZeroExitFails(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	for _, text := range []string{"", "not logged in"} {
		exec := &rvStubExec{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
			return executor.ExecResult{ExitCode: 7, ResultText: text}, nil
		}}
		got := Run(context.Background(), repo, exec, nil, rvOpts(base, rvProfile("glm", config.KindCLITemplate, "glm", config.LaneFree)))
		if got[0].State != StateFailed || !strings.Contains(got[0].Reason, "7") || !strings.Contains(got[0].Reason, text) {
			t.Fatalf("%q: ожидали failed с кодом 7: %+v", text, got[0])
		}
	}
}

// AGENTS.md-ссылка за пределы рабочей копии сервису ревьюера не уходит.
func TestReviewRulesLinkOutsideIsIgnored(t *testing.T) {
	dir, outside := t.TempDir(), filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOPSECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if got := readAgentsMD(dir); got != nil {
		t.Fatalf("прочитан файл вне копии: %q", got)
	}
}
