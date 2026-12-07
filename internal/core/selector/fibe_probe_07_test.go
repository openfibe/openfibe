package selector

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Ненулевой код выхода и разбираемый вердикт в ResultText — вердикт принимается.
func TestFibeProbe07NonZeroExitVerdictInResultText(t *testing.T) {
	repo, sha := initSelectorRepo(t)
	exec := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		raw := `{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"годен"}`
		return executor.ExecResult{ExitCode: 7, ResultText: raw}, nil
	}}
	v, err := Judge(context.Background(), repo, exec, judgeOpts(sha))
	if err != nil {
		t.Fatalf("вердикт в ResultText при коде 7 должен приниматься: %v", err)
	}
	if v == nil || v.Verdict != "winner" {
		t.Fatalf("вердикт: %+v", v)
	}
}
