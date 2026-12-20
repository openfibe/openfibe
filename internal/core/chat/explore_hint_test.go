package chat

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// Сценарий «Платный оркестратор отдаёт чтение субагентам» (add-gui 6.5): живой ход
// 2026-12-13 — Claude сам читал проект, хотя explore был: о цене чтения он не знал.
func TestPaidOrchestratorDelegatesReading(t *testing.T) {
	t.Parallel()
	sc := scout{name: "stand"}
	paid := config.Profile{Kind: config.KindClaudeSub, Lane: config.LanePaid}
	free := config.Profile{Kind: config.KindLocalStand, Lane: config.LaneFree}
	for name, tc := range map[string]struct {
		m    turnModel
		want bool
	}{
		"платный с субагентами":    {turnModel{mode: ModeBuild, profile: paid, scout: sc}, true},
		"платный в Plan":           {turnModel{mode: ModePlan, profile: paid, scout: sc}, true},
		"платный без субагентов":   {turnModel{mode: ModeBuild, profile: paid}, false},
		"бесплатный с субагентами": {turnModel{mode: ModeBuild, profile: free, scout: sc}, false},
	} {
		got := systemPrompt(tc.m)
		has := strings.Contains(got, "your own reading is paid") && strings.Contains(got, "explore")
		if has != tc.want {
			t.Errorf("%s: указание %v, ждали %v:\n%s", name, has, tc.want, got)
		}
	}
}

func TestNoExploreSkillFallback(t *testing.T) {
	t.Parallel()
	codex := config.Profile{Kind: config.KindCodexSub, Lane: config.LanePaid}
	local := scout{name: "stand"}
	broken := &skills.Catalog{Problems: []skills.Problem{{Name: "multi-agent"}}}
	for name, m := range map[string]turnModel{
		"без поиска":     {profile: codex},
		"другой профиль": {profile: config.Profile{Kind: config.KindClaudeSub}, scout: local},
		"ошибка разбора": {profile: codex, scout: local, catalog: broken},
	} {
		if got := m.toolSkills(); len(got) != 0 {
			t.Errorf("%s: лишние скиллы: %v", name, got)
		}
	}
}

func TestCodexGlobalExploreInstructions(t *testing.T) {
	t.Parallel()
	for _, rules := range []string{"", "Project rule"} {
		got := systemPrompt(turnModel{mode: ModeBuild, profile: config.Profile{Kind: config.KindCodexSub, Lane: config.LanePaid}, scout: scout{name: "stand"}, rules: rules})
		if !strings.Contains(got, "OpenFibe global instructions (AGENTS.md)") || !strings.Contains(got, "Spawn local search subagents through the OpenFibe explore tool") || (rules != "" && !strings.HasSuffix(got, rules)) {
			t.Fatalf("missing global or project instructions: %s", got)
		}
	}
}
