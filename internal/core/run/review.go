package run

import (
	"context"
	"time"

	"github.com/openfibe/openfibe/internal/core/codex"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/sandbox"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// DefaultExecutor — исполнитель прогона по умолчанию: выбор по полю профиля, а
// профили kind api идут во встроенный цикл с ключом из keys (advisory-reviewers,
// design §4); nil — ключей нет. version — версия программы для имени
// клиента (opencode-go, design §3).
func DefaultExecutor(keys secrets.KeyGetter, version string) executor.Executor {
	return executor.Dispatch{
		CLI:    executor.NewCLIExecutor(""),
		Native: native.New(native.Options{Keys: keys, Version: version}),
		Codex:  codex.New(),
	}
}

// reviewInput — что нужно шагу ревью, кроме отчёта.
type reviewInput struct {
	mode               config.Mode
	names              []string // ревьюеры режима
	config             *config.Config
	taskPrompt         string
	patch              string
	agentTimeout       time.Duration
	isolatedSnapshot   bool
	sandbox            sandbox.Env
	ignoreRepoSettings bool
	save               func(*RunReport) error
}

// reviewWinner — шаг ревьюеров-советников по отчёту с уже собранной веткой
// (advisory-reviewers, design §3). Статус, победителя и ветку он не меняет, в том
// числе при прерывании. Ошибка — только сбой сохранения отчёта до первого вызова:
// тогда ревьюеры не запускаются, платить за замечания без отчёта незачем.
func (e *Engine) reviewWinner(ctx context.Context, repo *gitx.Repo, report *RunReport, em *emitter, in reviewInput) error {
	if len(in.names) == 0 {
		return nil
	}
	profiles := make([]config.Profile, 0, len(in.names))
	for _, name := range in.names {
		profiles = append(profiles, in.mode.ForRole("reviewer/"+name, in.config.Profiles[name]))
	}
	// Промежуточное сохранение перед ревью не завершает измерения.
	if em.timing != nil {
		report.Timing = em.timing.Snapshot()
	}
	if em.session != nil {
		report.Generation = append(em.previousGeneration, em.session.History()...)
	}
	em.stamp(report)
	if err := saveJoin(in.save, report, nil); err != nil {
		return err
	}
	em.start(StageReview)
	for i, name := range in.names {
		em.emit(Event{Kind: EventReviewStart, Index: i + 1, Reviewer: name, Model: modelOf(profiles[i]), Paid: profiles[i].Lane == config.LanePaid})
	}
	opts := review.Options{
		TaskID:             report.TaskID,
		TaskPrompt:         in.taskPrompt,
		FrozenBase:         report.FrozenSHA,
		Patch:              in.patch,
		AuthorFamily:       report.AuthorFamily,
		Reviewers:          profiles,
		AgentTimeout:       in.agentTimeout,
		IsolatedSnapshot:   in.isolatedSnapshot,
		Sandbox:            in.sandbox,
		IgnoreRepoSettings: in.ignoreRepoSettings,
		UsageSink:          em.usageSink(),
		Spend: func() bool {
			if report.PaidCalls >= report.MaxPaidCalls {
				return false
			}
			em.spend(&report.PaidCalls)
			return true
		},
		OnDone: func(index int, r review.Review) {
			// Токены ревьюера входят в счёт его полосы; у пропущенного их нет.
			em.addTokens(r.Lane == config.LanePaid, r.InputTokens, r.OutputTokens)
			em.emit(Event{Kind: EventReviewDone, Index: index, Review: &r})
		},
		// Допущенный ревьюер бесплатной полосы — начатый вызов; review_start приходит
		// и для пропущенных, поэтому счёт ведётся здесь. Платный ревьюер уже учтён
		// Spend → em.spend: вторым, бесплатным вызовом он не считается.
		OnStart: func(index int) {
			if profiles[index-1].Lane != config.LanePaid {
				em.startFreeCall()
			}
		},
	}
	if progress := em.progress(RoleReviewer); progress != nil {
		opts.OnProgress = func(index int, p executor.AgentProgress) { progress(index, "", p) }
	}
	report.Reviews = review.Run(ctx, repo, e.exec, e.prober, opts)
	return nil
}
