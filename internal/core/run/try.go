package run

// Проба набора инструментов (swarm-unknown-toolchain, design §3, §6): те же
// deps, setup и гейт, что в прогоне, но в одноразовой копии базы и без моделей.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Шаги пробы: TryResult.Step.
const (
	TryStepDeps  = "deps"
	TryStepSetup = "setup"
	TryStepCheck = "check"
)

// TrySpec — что проверить: набор из предложения на коммите BaseRef.
type TrySpec struct {
	TaskID   string
	RepoRoot string
	BaseRef  string // "" — HEAD
	// Config — конфиг проекта: его gate_cmd важнее check предложения, а
	// gate_timeout_min задаёт срок. Не меняется.
	Config    *config.Config
	Toolchain config.ToolchainConfig
	// GateTimeout — срок подготовки и проверки; 0 — как у прогона (ResolveGateTimeout).
	GateTimeout time.Duration
	Sandbox     sandbox.Env
}

// TryResult — итог пробы. Красная проба — результат без ошибки.
type TryResult struct {
	Passed bool
	// Step — на каком шаге остановилась проба: deps, setup или check.
	Step     string
	Command  string
	ExitCode int
	TimedOut bool
	// Output — конец вывода шага (не больше setupTail байт).
	Output   string
	Duration time.Duration
}

// TryToolchain создаёт копию базы, проверяет deps по .gitignore, выполняет
// setup и команду гейта, затем удаляет копию — всегда, и при отмене ctx.
// Ошибка — проба не состоялась (git, сбой среды, отмена).
func (e *Engine) TryToolchain(ctx context.Context, spec TrySpec) (TryResult, error) {
	t0 := time.Now()
	// Копия конфига: набор из предложения подставляется в неё, а не в конфиг вызывающего.
	var cfg config.Config
	if spec.Config != nil {
		cfg = *spec.Config
	}
	tcCfg := spec.Toolchain
	cfg.Toolchain = &tcCfg
	rs := RunSpec{RepoRoot: spec.RepoRoot, BaseRef: spec.BaseRef, Config: &cfg}
	if err := resolveToolchain(ctx, &rs); err != nil {
		return TryResult{}, err
	}
	tc := rs.Toolchain
	timeout := ResolveGateTimeout(spec.GateTimeout, spec.Config)
	base := spec.BaseRef
	if base == "" {
		base = "HEAD"
	}

	ws, err := gitx.NewRepoShared(spec.RepoRoot, e.WorktreeLocks()).CreateWorkspace(ctx, gitx.WorkspaceOptions{
		TaskID:     spec.TaskID,
		Name:       "try",
		BaseCommit: base,
	})
	if err != nil {
		return TryResult{}, fmt.Errorf("create try worktree: %w", err)
	}
	// Контекст очистки не отменяется: копия удаляется и после отмены пробы.
	defer func() { _ = ws.Cleanup(context.Background()) }()

	red := func(step, cmd string, res gate.Result) TryResult {
		return TryResult{
			Step: step, Command: cmd, ExitCode: res.ExitCode, TimedOut: res.TimedOut,
			Output: tail(res.Output, setupTail), Duration: time.Since(t0),
		}
	}
	// aborted — проба прервана отменой: итога нет, только ошибка.
	aborted := func(err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("toolchain try interrupted: %w", ctxErr)
		}
		return err
	}

	if len(tc.Deps) > 0 {
		if err := checkDepsIgnored(ctx, ws.Path, tc.Deps); err != nil {
			var bad depsNotIgnoredError
			if !errors.As(err, &bad) {
				return TryResult{}, aborted(err)
			}
			return TryResult{Step: TryStepDeps, Output: tail(err.Error(), setupTail), Duration: time.Since(t0)}, nil
		}
	}
	if tc.Setup != "" {
		res, err := executor.ProjectCommand(ctx, tc.Serial, func() (gate.Result, error) { return runSetupResult(ctx, spec.Sandbox, ws.Path, tc.Setup, timeout) })
		if err != nil {
			return TryResult{}, aborted(err)
		}
		if err := ctx.Err(); err != nil {
			return TryResult{}, aborted(err)
		}
		if !res.Passed {
			return red(TryStepSetup, tc.Setup, res), nil
		}
	}
	res, err := executor.ProjectCommand(ctx, tc.Serial, func() (gate.Result, error) { return gate.RunIn(ctx, spec.Sandbox, ws.Path, rs.GateCmd, timeout) })
	if err != nil {
		return TryResult{}, aborted(fmt.Errorf("toolchain check: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return TryResult{}, aborted(err)
	}
	out := red(TryStepCheck, rs.GateCmd, res)
	out.Passed = res.Passed
	return out, nil
}
