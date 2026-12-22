package swarm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

func (c CandidateResult) CanRecheck() bool { return c.DQ == "" && strings.TrimSpace(c.Patch) != "" }

// Для обоих проходов используем чистые копии и одну очередь команд при serial.
func (r *Runner) onPatches(ctx context.Context, opts BestOfNOptions, candidates []CandidateResult, visit func(int, *gitx.Workspace, string) error) error {
	jobs := max(1, opts.OptimalJobs)
	if opts.Toolchain != nil && opts.Toolchain.Serial {
		jobs = 1
	}
	slots := make(chan struct{}, jobs)
	var wg sync.WaitGroup
	errs := make([]error, len(candidates))
	for i, c := range candidates {
		if !c.CanRecheck() {
			continue
		}
		slots <- struct{}{}
		if ctx.Err() != nil {
			<-slots
			break
		}
		wg.Go(func() {
			defer func() { <-slots }()
			name := fmt.Sprintf("check-c%d", c.Index)
			ws, err := r.repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: opts.TaskID, Name: name, BaseCommit: opts.FrozenBase, IsolatedSnapshot: opts.IsolatedSnapshot, WithDeps: true})
			if err != nil {
				errs[i] = fmt.Errorf("create %s: %w", name, err)
				return
			}
			defer func() { _ = ws.Cleanup(context.Background()) }()
			if err = ws.ApplyPatch(ctx, c.Patch); err != nil {
				errs[i] = fmt.Errorf("apply patch for %s: %w", name, err)
				return
			}
			if ctx.Err() == nil {
				errs[i] = visit(i, ws, name)
			}
		})
	}
	wg.Wait()
	return errors.Join(ctx.Err(), errors.Join(errs...))
}

// Recheck сохраняет прежний итог, пока новый гейт не завершён.
func (r *Runner) Recheck(ctx context.Context, opts BestOfNOptions, candidates []CandidateResult) ([]CandidateResult, error) {
	out := slices.Clone(candidates)
	err := r.onPatches(ctx, opts, candidates, func(i int, ws *gitx.Workspace, name string) error {
		local := opts
		if q := executor.ProjectQueue(ctx); q != nil && opts.Toolchain != nil && opts.Toolchain.Serial {
			local.turn = &turn{queue: q}
			defer local.turn.leave()
		}
		next, err := checkPatch(ctx, local, ws, name, candidates[i])
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		out[i] = next
		if opts.OnCandidateDone != nil {
			opts.OnCandidateDone(next)
		}
		return nil
	})
	return out, err
}

// CompileTests собирает пакеты без выполнения тестов, отдельно от гейтов.
func (r *Runner) CompileTests(ctx context.Context, opts BestOfNOptions, candidates []CandidateResult, pkgs []string) ([]string, error) {
	logs := make([]string, len(candidates))
	tc := opts.Toolchain
	if tc == nil || !tc.GoSyntax || !slices.Contains(tc.Commands, "go") {
		return logs, nil
	}
	err := r.onPatches(ctx, opts, candidates, func(i int, ws *gitx.Workspace, name string) error {
		bad, err := gate.VerifyManifest(ws.Path, opts.Manifest)
		if err != nil {
			return fmt.Errorf("check frozen tests of %s: %w", name, err)
		}
		if len(bad) > 0 {
			return fmt.Errorf("check frozen tests of %s: changed %q", name, bad)
		}
		for _, pkg := range pkgs {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			args := []string{}
			if tc.Dir != "" {
				args = append(args, "-C", tc.Dir)
			}
			args = append(args, "test", "-c", "-gcflags=-e", "-o", "/dev/null", pkg)
			result, err := executor.ProjectCommand(ctx, tc.Serial, func() (gate.Result, error) {
				return gate.RunCommand(ctx, opts.Sandbox, ws.Path, opts.GateTimeout, "go", args...)
			})
			if err != nil {
				return fmt.Errorf("compile tests for %s: %w", name, err)
			}
			if !result.TimedOut {
				logs[i] += "\n" + result.Output
			}
		}
		return nil
	})
	return logs, err
}
