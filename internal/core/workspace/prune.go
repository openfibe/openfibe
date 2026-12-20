package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"

	"github.com/openfibe/openfibe/internal/core/gitx"
)

// PruneOps — зависимость очистки пропавших регистраций рабочих копий:
// проверка с подтверждением (PruneChecked) и число недостижимых коммитов
// detached-копии (CountUnreachable).
type PruneOps interface {
	PruneChecked(ctx context.Context, dir string, check func([]gitx.PruneCandidate) error) error
	CountUnreachable(ctx context.Context, dir, oid, baseRef string) (int, error)
}

// pruneOpsImpl — реализация поверх gitx; locks может быть nil.
type pruneOpsImpl struct {
	locks *gitx.WorktreeLocks
}

// NewPruneOps создаёт PruneOps поверх gitx с общим реестром мьютексов
// worktree; locks может быть nil.
func NewPruneOps(locks *gitx.WorktreeLocks) PruneOps {
	return &pruneOpsImpl{locks: locks}
}

func (o *pruneOpsImpl) PruneChecked(ctx context.Context, dir string, check func([]gitx.PruneCandidate) error) error {
	return gitx.NewRepoShared(dir, o.locks).PruneChecked(ctx, check)
}

func (o *pruneOpsImpl) CountUnreachable(ctx context.Context, dir, oid, baseRef string) (int, error) {
	return gitx.NewRepoShared(dir, o.locks).CountUnreachable(ctx, oid, baseRef)
}

// WithPruneOps задаёт необязательную зависимость PruneOps; возвращает s.
func (s *Service) WithPruneOps(o PruneOps) *Service {
	s.prune = o
	return s
}

// PrunePlan — подтверждённый план очистки: Paths — отсортированные пути
// пропавших копий, готовые к удалению; Warnings — предупреждения плана
// (detached_unreachable с Count и Path).
type PrunePlan struct {
	Paths    []string
	Warnings []Warning
}

// PlanPrune строит план очистки пропавших регистраций: доступность проекта
// и каждая пропавшая копия проходят проверки занятости, связи роя и
// недостижимых коммитов; отказ — *Refusal.
func (s *Service) PlanPrune(ctx context.Context, dir string) (PrunePlan, error) {
	if s.prune == nil {
		return PrunePlan{}, fmt.Errorf("prune operations are not configured")
	}
	ov, err := s.Overview(ctx, dir)
	if err != nil {
		return PrunePlan{}, err
	}
	if ov.Availability != Available {
		return PrunePlan{}, &Refusal{Kind: RefusalGitFailed,
			Err: fmt.Errorf("project is not available: %s", ov.Availability)}
	}
	groups := [][]Worktree{ov.Worktrees, ov.Swarm}
	// Битая копия (каталог на месте, регистрация — под prune) блокирует план.
	for _, group := range groups {
		for _, w := range group {
			if w.Broken {
				return PrunePlan{}, &Refusal{Kind: RefusalPruneBlocked, Path: w.Path, Reason: "existing_dir"}
			}
		}
	}
	var paths []string
	var warnings []Warning
	for _, group := range groups {
		for _, w := range group {
			// Кандидат — пропавшая и не заблокированная копия.
			if !w.Missing || w.Locked {
				continue
			}
			if w.Busy.Kind == BusyWorking {
				return PrunePlan{}, &Refusal{Kind: RefusalPruneBlocked, Path: w.Path, Reason: "busy"}
			}
			if w.Swarm != nil {
				if !w.Swarm.Linked {
					return PrunePlan{}, &Refusal{Kind: RefusalPruneBlocked, Path: w.Path, Reason: "unknown_link"}
				}
				if w.Swarm.Protected {
					return PrunePlan{}, &Refusal{Kind: RefusalPruneBlocked, Path: w.Path, Reason: "protected_run"}
				}
			}
			// Detached с пустым HEAD не проверяем: база не определяется.
			if w.Detached && w.HEAD != "" {
				ref := ""
				// Сбой определения базы — отказ: иначе риск потери коммитов
				// считался бы без базы.
				if s.inspector != nil {
					b, ok, dErr := s.inspector.DetectBase(ctx, dir)
					if dErr != nil {
						return PrunePlan{}, gitFailed(dErr)
					}
					if ok {
						ref = b.Ref
					}
				}
				n, cErr := s.prune.CountUnreachable(ctx, dir, w.HEAD, ref)
				if cErr != nil {
					return PrunePlan{}, gitFailed(cErr)
				}
				if n > 0 {
					warnings = append(warnings, Warning{Kind: WarningDetachedUnreachable, Count: n, Path: w.Path})
				}
			}
			paths = append(paths, w.Path)
		}
	}
	sort.Strings(paths)
	sort.Slice(warnings, func(i, j int) bool { return warnings[i].Path < warnings[j].Path })
	return PrunePlan{Paths: paths, Warnings: warnings}, nil
}

// PruneMissing выполняет подтверждённый план: свежий план пересчитывается
// до захвата замка git (внутри check обзор не запускается); dry-run-кандидат
// вне плана — отказ unexpected, вне свежего плана — protected; после очистки
// возвращаются предупреждения not_pruned по оставшимся зарегистрированным
// путям плана (отсортированы по Path).
func (s *Service) PruneMissing(ctx context.Context, dir string, plan PrunePlan) ([]Warning, error) {
	if s.prune == nil {
		return nil, fmt.Errorf("prune operations are not configured")
	}
	// Свежий план — до PruneChecked: замок git держится на весь вызов.
	fresh, err := s.PlanPrune(ctx, dir)
	if err != nil {
		return nil, err
	}
	planSet := make(map[string]bool, len(plan.Paths))
	for _, p := range plan.Paths {
		planSet[normalize(p)] = true
	}
	freshSet := make(map[string]bool, len(fresh.Paths))
	for _, p := range fresh.Paths {
		freshSet[normalize(p)] = true
	}
	// Предупреждения по подтверждённым путям должны совпасть с показанными:
	// иначе (например, вырос риск потери detached-коммитов) пользователь
	// подтверждал другое — отказ state_changed до очистки.
	var freshWarn []Warning
	for _, w := range fresh.Warnings {
		if planSet[normalize(w.Path)] {
			freshWarn = append(freshWarn, w)
		}
	}
	if !slices.Equal(freshWarn, plan.Warnings) {
		return nil, &Refusal{Kind: RefusalStateChanged}
	}
	check := func(cands []gitx.PruneCandidate) error {
		for _, c := range cands {
			// Файл gitdir пропал — путь копии неизвестен, чистить нельзя.
			if c.Path == "" {
				return &Refusal{Kind: RefusalGitFailed,
					Err: fmt.Errorf("worktree registration %s has no gitdir path", c.ID)}
			}
			p := normalize(c.Path)
			if _, lErr := os.Lstat(p); lErr == nil {
				return &Refusal{Kind: RefusalPruneBlocked, Path: p, Reason: "existing_dir"}
			}
			if !planSet[p] {
				return &Refusal{Kind: RefusalPruneBlocked, Path: p, Reason: "unexpected"}
			}
			if !freshSet[p] {
				return &Refusal{Kind: RefusalPruneBlocked, Path: p, Reason: "protected"}
			}
		}
		return nil
	}
	if err := s.prune.PruneChecked(ctx, dir, check); err != nil {
		var ref *Refusal
		if errors.As(err, &ref) {
			// Служебные файлы git не трогаем: регистрация без gitdir остаётся
			// как есть, отказ GitFailed называет её ID.
			return nil, err
		}
		// Прочие сбои (в том числе *gitx.GitError) — git_failed со stderr.
		return nil, gitFailed(err)
	}
	entries, err := s.git.Worktrees(ctx, dir)
	if err != nil {
		return nil, gitFailed(err)
	}
	registered := make(map[string]bool, len(entries))
	for _, e := range entries {
		registered[normalize(e.Path)] = true
	}
	var notPruned []Warning
	for _, p := range plan.Paths {
		if registered[normalize(p)] {
			notPruned = append(notPruned, Warning{Kind: WarningNotPruned, Path: normalize(p)})
		}
	}
	sort.Slice(notPruned, func(i, j int) bool { return notPruned[i].Path < notPruned[j].Path })
	return notPruned, nil
}
