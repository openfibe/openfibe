package run

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// RecoveryGate создаётся движком, команда из отчёта на диске не исполняется.
type RecoveryGate struct {
	Command, Dir string
	Timeout      time.Duration
	Setup        string
	Deps, Tests  []string
	Sandbox      *sandbox.Info
	Isolated     bool
}

func (g RecoveryGate) IsTest(name string) bool {
	return (toolchain.Toolchain{Dir: g.Dir, Tests: g.Tests}).IsTest(name)
}

func (g RecoveryGate) Check(ctx context.Context, root, head string, env sandbox.Env) (result gate.Result, err error) {
	if g.Command == "" || g.Timeout <= 0 {
		return result, errors.New("missing original gate command or deadline")
	}
	if g.Sandbox != nil && (env == nil || env.Info() != *g.Sandbox) {
		return result, errors.New("restore the original swarm sandbox")
	}
	repo := gitx.NewRepo(root)
	opts := gitx.WorkspaceOptions{TaskID: "recovery-" + newRunID(), Name: "setup", BaseCommit: head, IsolatedSnapshot: g.Isolated}
	if g.Setup != "" || len(g.Deps) > 0 {
		base, e := repo.CreateWorkspace(ctx, opts)
		if e != nil {
			return result, fmt.Errorf("prepare recovery: %w", e)
		}
		defer func() { err = errors.Join(err, base.Cleanup(context.Background())) }()
		if len(g.Deps) > 0 {
			if err = checkDepsIgnored(ctx, base.Path, g.Deps); err != nil {
				return result, err
			}
		}
		if g.Setup != "" {
			if _, err = runSetup(ctx, env, base.Path, g.Setup, g.Timeout); err != nil {
				return result, err
			}
		}
		if len(g.Deps) > 0 {
			repo.PrepareDeps = func(ctx context.Context, dst string) error { return cloneDeps(ctx, base.Path, dst, g.Deps) }
			opts.WithDeps = true
		}
	}
	opts.Name = "check"
	ws, e := repo.CreateWorkspace(ctx, opts)
	if e != nil {
		return result, fmt.Errorf("create recovery workspace: %w", e)
	}
	defer func() { err = errors.Join(err, ws.Cleanup(context.Background())) }()
	return gate.RunIn(ctx, env, ws.Path, g.Command, g.Timeout)
}
