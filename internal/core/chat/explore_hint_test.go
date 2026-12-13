package chat

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарий «Платный оркестратор отдаёт чтение субагентам» (add-gui 6.5): живой ход
// 2026-12-13 — Claude сам читал проект, хотя explore был: о цене чтения он не знал.
func TestPaidOrchestratorDelegatesReading(t *testing.T) {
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
