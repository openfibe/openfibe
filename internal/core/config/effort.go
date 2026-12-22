package config

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// EffortLevels — варианты транспорта. Каталог Codex уточняет их для выбранной модели.
func (p Profile) EffortLevels() []string {
	switch p.Kind {
	case KindCodexSub:
		return []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	case KindCLITemplate:
		if !strings.EqualFold(filepath.Base(p.Program), "claude") {
			return nil
		}
	case KindAPI:
		origin, err := Origin(p.BaseURL)
		if err != nil {
			return nil
		}
		if origin == "https://api.deepseek.com" {
			return []string{"low", "high", "max"}
		}
		if p.FormatOf() == FormatOpenAI {
			if origin == "https://generativelanguage.googleapis.com" {
				return []string{"low", "medium", "high"}
			}
			return []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
		}
		if origin != "https://api.anthropic.com" {
			return nil
		}
	case KindClaudeSub:
	default:
		return nil
	}
	model := strings.ToLower(p.Model)
	switch {
	case strings.Contains(model, "-4-6"), strings.Contains(model, "-4.6"):
		return []string{"low", "medium", "high", "max"}
	case strings.Contains(model, "opus-4-5"):
		return []string{"low", "medium", "high"}
	case strings.Contains(model, "-4-5"), strings.HasPrefix(model, "claude-3"):
		return nil
	}
	return []string{"low", "medium", "high", "xhigh", "max"}
}

// ForRole меняет только копию профиля, даже если несколько ролей ведёт одна модель.
func (m Mode) ForRole(role string, p Profile) Profile {
	p.Effort = m.Effort[role]
	return p
}

func (m Mode) validateEffort(c *Config) error {
	roles := map[string]string{"planner": m.PlannerProfile(), "orchestrator": m.Orchestrator, "candidate": m.Local}
	if m.Name != ModeCheap {
		roles["judge"] = m.JudgeProfile()
		roles["test_author"] = cmp.Or(m.TestAuthor, m.Paid)
		roles["probe_author"] = m.Paid
		roles["escalation"] = m.Paid
		if m.Name == ModeQuality {
			roles["paid_candidate"] = m.Paid
		}
		for _, r := range m.Reviewers {
			roles["reviewer/"+r] = r
		}
	}
	for role, value := range m.Effort {
		name := roles[role]
		if name == "" {
			return fmt.Errorf("modes.%s.effort.%s: role has no model in this mode", m.Name, role)
		}
		if !slices.Contains(c.Profiles[name].EffortLevels(), value) {
			return fmt.Errorf("modes.%s.effort.%s: unsupported effort %q for profile %s", m.Name, role, value, name)
		}
	}
	return nil
}

// OrchestratorEffort не переносит усилие режима на другую модель чата.
func (m Mode) OrchestratorEffort(name string) string {
	if name == m.Orchestrator {
		return m.Effort["orchestrator"]
	}
	return ""
}
