package selector_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

type probeExec struct {
	res executor.ExecResult
}

func (p *probeExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	return p.res, nil
}

func probeRepo(t *testing.T) (*gitx.Repo, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	run("config", "user.name", "t")
	run("config", "user.email", "t@l")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/d\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("commit", "-qm", "base")
	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

func probeGroups() []selector.UniqueGroup {
	return []selector.UniqueGroup{{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: "diff --git a/x.go b/x.go\n+x\n"}, MemberIndices: []int{1}}}
}

// Отказ с IsError распознаётся, даже если ResultText выглядит как вердикт; таймаут — текст «таймаут».
func TestProbeJudgeUnavailableVariants(t *testing.T) {
	repo, sha := probeRepo(t)
	opts := selector.JudgeOptions{
		TaskID: "p1", TaskPrompt: "t", FrozenBase: sha, AuthorFamily: "qwen",
		JudgeProfile: config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid},
		Groups:       probeGroups(), Timeout: time.Minute,
	}
	v, err := selector.Judge(context.Background(), repo,
		&probeExec{res: executor.ExecResult{IsError: true, ExitCode: 1, ResultText: "winner-A-limit"}}, opts)
	if v != nil || !errors.Is(err, selector.ErrAgentUnavailable) || !strings.Contains(err.Error(), "winner-A-limit") {
		t.Fatalf("IsError: получили %+v, %v", v, err)
	}
	v, err = selector.Judge(context.Background(), repo,
		&probeExec{res: executor.ExecResult{TimedOut: true, ExitCode: -1}}, opts)
	if v != nil || !errors.Is(err, selector.ErrAgentUnavailable) || !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("TimedOut: получили %+v, %v", v, err)
	}
}
