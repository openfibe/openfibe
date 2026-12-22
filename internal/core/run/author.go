package run

import (
	"context"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"os/exec"
	"path"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/swarm"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

type authorStep struct {
	engine      *Engine
	repo        *gitx.Repo
	em          *emitter
	spec        RunSpec
	report      *RunReport
	local, paid config.Profile
}

func (s *authorStep) fallback(ctx context.Context) (config.Profile, string) {
	name := s.spec.mode.Orchestrator
	if s.spec.ReserveModel != nil {
		name = *s.spec.ReserveModel
	}
	p, ok := s.spec.Config.Profiles[name]
	switch {
	case name == "":
		return p, "fallback unavailable: no orchestrator configured"
	case !ok:
		return p, fmt.Sprintf("fallback unavailable: profile %q not found", name)
	case p.Kind == config.KindAPI:
		return p, "fallback unavailable: API profiles cannot run swarm roles"
	case name == s.spec.mode.Local:
		return s.local, ""
	case p.Kind == config.KindLocalStand:
		observe := scheduler.From(ctx).Probe(p)
		probe, err := s.engine.prober.Probe(ctx, p)
		if err != nil {
			return p, fmt.Sprintf("fallback unavailable: probe %s: %v", name, err)
		}
		if probe == nil || probe.ModelID == "" {
			return p, "fallback unavailable: no active model on " + name
		}
		observe(probe.ModelID)
		p.Model = probe.ModelID
		if probe.Family != "" {
			p.Family = probe.Family
		}
	}
	return p, ""
}

// Подставной исполнитель не требует установки программ подписки.
func authorProgram(e executor.Executor, p config.Profile) error {
	if p.ExecutorName() == config.ExecutorNative {
		return nil
	}
	switch d := e.(type) {
	case executor.Dispatch:
		if p.Kind == config.KindCodexSub {
			e = d.Codex
		} else {
			e = d.CLI
		}
	case *executor.Dispatch:
		return authorProgram(*d, p)
	}
	if p.Kind == config.KindCodexSub {
		if _, ok := e.(*codex.Executor); ok || p.Program != "" {
			_, err := codex.Find(p.Program)
			return err
		}
		return nil
	}
	bin := p.Program
	if cli, ok := e.(*executor.CLIExecutor); ok && bin == "" {
		bin = cli.Binary
	}
	if bin != "" {
		_, err := exec.LookPath(bin)
		return err
	}
	return nil
}

func (s *authorStep) call(ctx context.Context, p config.Profile, fallback bool, previous string, fix *testauthor.Correction) (testauthor.Attempt, string, error) {
	var a testauthor.Attempt
	spec, rep, em := s.spec, s.report, s.em
	paid := p.Lane == config.LanePaid
	remaining := spec.MaxPaidCalls - rep.PaidCalls
	if paid && fix != nil && remaining < 2 {
		return a, fmt.Sprintf("fallback skipped: %d paid calls remaining, need 2 for correction and judge", remaining), nil
	}
	if paid && remaining <= 0 {
		return a, "paid call limit reached for " + p.Name, nil
	}
	if err := authorProgram(s.engine.exec, p); err != nil {
		return a, fmt.Sprintf("profile %s unavailable: %v", p.Name, err), nil
	}
	n := len(rep.TestAuthor.Attempts) + 1
	opts := testauthor.Options{
		TaskID: spec.TaskID, TaskPrompt: spec.TaskPrompt, BaseCommit: rep.BaseSHA,
		Attempt: n, Profile: p, Fallback: fallback, PreviousFailure: previous,
		GateCmd: spec.GateCmd, GateTimeout: spec.GateTimeout, AgentTimeout: spec.AgentTimeout,
		Sandbox: spec.Sandbox, Toolchain: spec.Toolchain, UsageSink: em.usageSink(),
		OnProgress: attemptProgress(em, n),
	}
	started := false
	opts.OnStart = func() {
		started = true
		em.emit(Event{Kind: EventStageStart, Stage: StageTestAuthor, Model: modelOf(p), Paid: paid, Fix: fix != nil, Fallback: fallback})
		if paid {
			em.spend(&rep.PaidCalls)
		} else {
			em.startFreeCall()
		}
	}
	var err error
	if fix == nil {
		a, err = testauthor.Run(ctx, s.repo, s.engine.exec, opts)
	} else {
		a, err = testauthor.Fix(ctx, s.repo, s.engine.exec, opts, *fix)
	}
	if started {
		em.addTokens(paid, a.InputTokens, a.OutputTokens)
		if !paid {
			rep.LocalInTokens += a.InputTokens
			rep.LocalOutTokens += a.OutputTokens
		}
		if a.InputTokens > 0 || a.OutputTokens > 0 || a.Fix || a.Fallback || a.Failure != "" {
			em.emit(Event{Kind: EventStageUsage, Stage: StageTestAuthor, InputTokens: a.InputTokens, OutputTokens: a.OutputTokens, Reason: a.Failure, Accepted: a.Accepted})
		}
	}
	if ctx.Err() != nil {
		return a, "", ctx.Err()
	}
	if err != nil {
		return a, "", err
	}
	rep.TestAuthor.Attempts = append(rep.TestAuthor.Attempts, a)
	return a, a.Failure, nil
}

func (s *authorStep) create(ctx context.Context) (testauthor.Attempt, string, error) {
	explicit := s.spec.mode.TestAuthor
	profiles := testAuthorProfiles(s.spec.Slider, s.local, s.paid)
	if explicit != "" {
		p, ok := s.spec.Config.Profiles[explicit]
		if !ok {
			return testauthor.Attempt{}, "unknown test author " + explicit, nil
		}
		profiles = []config.Profile{p, {}}
	}
	var failures []string
	var previous string
	for i, p := range profiles {
		fallback := i > 0 && explicit != ""
		if fallback {
			var why string
			p, why = s.fallback(ctx)
			if why != "" {
				failures = append(failures, why)
				break
			}
		}
		if !fallback && p.Lane == config.LanePaid {
			p = s.spec.mode.ForRole("test_author", p)
		}
		a, why, err := s.call(ctx, p, fallback, previous, nil)
		if err != nil || a.Accepted {
			return a, "", err
		}
		failures = append(failures, p.Name+": "+why)
		if a.Attempt == 0 {
			break
		}
		if explicit != "" {
			previous = why
		}
	}
	return testauthor.Attempt{}, "no attempt was accepted: " + strings.Join(failures, "; "), nil
}

func (s *authorStep) freeze(ctx context.Context, sha string) (*gate.Manifest, error) {
	ws, err := s.repo.CreateWorkspace(ctx, gitx.WorkspaceOptions{TaskID: s.spec.TaskID, Name: "manifest", BaseCommit: sha, IsolatedSnapshot: s.spec.IsolatedSnapshot})
	if err != nil {
		return nil, err
	}
	defer func() { _ = ws.Cleanup(context.Background()) }()
	tc := s.spec.Toolchain
	manifest, err := gate.BuildManifestFor(ws.Path, nil, tc.IsTest, tc.Deps)
	if err == nil {
		s.report.FrozenSHA = sha
	}
	return manifest, err
}

func commonErrors(src testauthor.Sources, candidates []swarm.CandidateResult, extra []string) []testauthor.Diagnostic {
	var logs []string
	for i, c := range candidates {
		if c.GatePassed {
			return nil
		}
		if c.CanRecheck() {
			log := c.GateOutput
			if extra != nil {
				log += "\n" + extra[i]
			}
			logs = append(logs, log)
		}
	}
	return src.Common(logs, extra != nil)
}

func broken(d testauthor.Diagnostic, reason string) string {
	return fmt.Sprintf("the frozen tests are broken (%s:%d: %s) and were not fixed: %s", d.File, d.Line, d.Message, reason)
}

func (s *authorStep) correct(ctx context.Context, runner *swarm.Runner, opts *swarm.BestOfNOptions, accepted testauthor.Attempt) (string, error) {
	r := s.report
	tc := s.spec.Toolchain
	src := testauthor.ParseSources(accepted.Contents, tc.Dir, accepted.Module)
	ds := commonErrors(src, r.Candidates, nil)
	if len(ds) == 0 {
		return "", nil
	}
	r.TestAuthor.Errors = ds
	var pkgs []string
	for _, d := range ds {
		dir := path.Dir(strings.TrimPrefix(d.File, tc.Dir+"/"))
		if dir != "." {
			dir = "./" + dir
		}
		if !slices.Contains(pkgs, dir) {
			pkgs = append(pkgs, dir)
		}
	}
	logs, err := runner.CompileTests(ctx, *opts, r.Candidates, pkgs)
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	r.TestAuthor.Errors = commonErrors(src, r.Candidates, logs)
	p := s.local
	fallback := s.spec.mode.TestAuthor != ""
	if fallback {
		if accepted.Fallback {
			return broken(ds[0], "fallback already used"), nil
		}
		var why string
		p, why = s.fallback(ctx)
		if why != "" {
			return broken(ds[0], why), nil
		}
	}
	a, reason, err := s.call(ctx, p, fallback, "", &testauthor.Correction{Frozen: r.FrozenSHA, Files: accepted.Contents, Errors: r.TestAuthor.Errors})
	if err != nil {
		return "", err
	}
	if !a.Accepted {
		return broken(ds[0], reason), nil
	}
	m, err := s.freeze(ctx, a.CommitSHA)
	if err != nil {
		return "", err
	}
	opts.Manifest, opts.FrozenBase = m, r.FrozenSHA
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	s.em.start(StageRecheck)
	r.Candidates, err = runner.Recheck(ctx, *opts, r.Candidates)
	if err != nil {
		return "", err
	}
	if again := commonErrors(testauthor.ParseSources(a.Contents, tc.Dir, accepted.Module), r.Candidates, nil); len(again) > 0 {
		return broken(again[0], "common test error after recheck"), nil
	}
	r.TestAuthor.Rechecked = true
	return "", nil
}
