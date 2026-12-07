package run

import (
	"context"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// add-skills-loader: подготовка скиллов прогона (design §3).

// discoverSkills находит скиллы по корням поиска; nil-корни — скиллы не ищутся.
// Разрешение shell берётся из конфигурации (skills.allow_shell — только глобальный слой).
func discoverSkills(roots []skills.Root, cfg *config.Config) (*skills.Catalog, error) {
	if roots == nil {
		return nil, nil
	}
	var allow []string
	if cfg != nil {
		allow = cfg.Skills.AllowShell
	}
	return skills.Discover(roots, allow)
}

// prepareSkills выбирает скиллы прогона и дописывает их блок к тексту задачи.
// Блок видит каждый шаг прогона и fibe select (он читает task.md).
// Без корней поиска скиллы не ищутся; непустой --skill при них — ошибка.
func prepareSkills(ctx context.Context, spec *RunSpec) error {
	if spec.SkillRoots == nil {
		return skills.Resolve(nil, spec.Skills)
	}
	cat, err := discoverSkills(spec.SkillRoots, spec.Config)
	if err != nil {
		return err
	}
	res, err := skills.Prepare(ctx, skills.Request{
		Catalog:  cat,
		Explicit: spec.Skills,
		Task:     spec.TaskPrompt,
		RepoRoot: spec.RepoRoot,
	})
	if err != nil {
		return err
	}
	spec.TaskPrompt += res.Block
	spec.appliedSkills = res.Applied
	spec.skillWarnings = res.Warnings
	return nil
}
