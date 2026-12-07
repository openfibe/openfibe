package run

import (
	"context"
	"sort"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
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
	spec.skillCatalog = buildSkillCatalog(cat, res.Applied)
	return nil
}

// buildSkillCatalog собирает каталог скиллов для кандидатов роя (design
// add-native-skills §3): все найденные скиллы, кроме внедрённых в текст задачи,
// по возрастанию имени; тела — с заглушками вместо shell-вставок. Скилл,
// пропущенный Prepare по лимиту блока, в Applied не попадает и потому входит
// в каталог: тело агент загрузит сам.
func buildSkillCatalog(cat *skills.Catalog, applied []skills.Applied) []executor.SkillRef {
	if cat == nil {
		return nil
	}
	injected := make(map[string]bool, len(applied))
	for _, a := range applied {
		injected[a.Name] = true
	}
	var out []executor.SkillRef
	for _, s := range cat.Skills {
		if injected[s.Name] {
			continue
		}
		out = append(out, executor.SkillRef{Name: s.Name, Description: s.Description, Body: skills.StubBody(s)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
