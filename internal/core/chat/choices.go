package chat

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/files"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/native/tools"
	"github.com/openfibe/openfibe/internal/core/skills"
)

// ClaudeMissing — почему профиль Claude не ведёт диалог: claude не найден.
const ClaudeMissing = "claude is not installed or not on PATH"

// ModelChoice — профиль, который можно выбрать моделью диалога.
type ModelChoice struct {
	Efforts     []string          `json:",omitempty"`
	ModeEffort  map[string]string `json:",omitempty"`
	CodexModel  *string           `json:",omitempty"`
	Name        string
	Paid        bool
	Claude      bool
	WebSearch   bool   // поиск через сервис модели (chat-web)
	Unavailable string // "" — можно выбрать; иначе причина
}

// SkillChoice — скилл для подсказки после «/».
type SkillChoice struct {
	Name        string
	Description string
}

// Models — профили, которые ведут диалог, из конфигурации репозитория, по имени.
func (s *Service) Models(ctx context.Context, repo string) ([]ModelChoice, error) {
	cfg, err := s.opts.Config(repo)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	var out []ModelChoice
	for name, p := range cfg.Profiles {
		c := ModelChoice{Name: name, Paid: p.Lane == config.LanePaid, WebSearch: searches(p)}
		switch {
		case p.Kind == config.KindLocalStand:
			if strings.TrimSpace(p.BaseURL) == "" {
				c.Unavailable = "the profile has no base_url"
			}
		case isClaude(p):
			c.Claude, c.Unavailable = true, s.claudeMissing(p)
		case isCodex(p):
			c.Unavailable = codexMissing(p)
		case p.Kind == config.KindAPI:
			_, c.Unavailable = s.apiKey(ctx, p)
		default:
			continue
		}
		c.Efforts = p.EffortLevels()
		if isCodex(p) {
			c.CodexModel = &p.Model
		}
		for _, slider := range []string{config.ModeCheap, config.ModeBalanced, config.ModeQuality} {
			m, err := cfg.Mode(slider)
			if err != nil {
				return nil, fmt.Errorf("list models: %w", err)
			}
			if level := m.OrchestratorEffort(name); level != "" {
				if c.ModeEffort == nil {
					c.ModeEffort = map[string]string{}
				}
				c.ModeEffort[slider] = level
			}
		}
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b ModelChoice) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// isClaude — профиль запускает claude: подписка или шаблон с программой claude.
func isClaude(p config.Profile) bool {
	if p.Kind == config.KindClaudeSub {
		return true
	}
	return p.Kind == config.KindCLITemplate && strings.EqualFold(filepath.Base(p.Program), "claude")
}

// isCodex — профиль подписки ChatGPT: ход ведёт codex.
func isCodex(p config.Profile) bool { return p.Kind == config.KindCodexSub }

// isExternal — ход ведёт внешняя программа: она помнит диалог своей сессией.
func isExternal(p config.Profile) bool { return isClaude(p) || isCodex(p) }

// searches — ищет ли модель профиля через свой сервис (stand-profiles «Поле
// профиля web_search»): поле, иначе Claude и API Anthropic.
func searches(p config.Profile) bool {
	if p.WebSearch != nil {
		return *p.WebSearch
	}
	if isClaude(p) {
		return true
	}
	if p.Kind != config.KindAPI || p.FormatOf() != config.FormatAnthropic {
		return false
	}
	u, err := url.Parse(p.BaseURL)
	return err == nil && strings.EqualFold(u.Hostname(), "api.anthropic.com")
}

// Skills — скиллы, которые увидит ход диалога в репозитории repo, по имени.
func (s *Service) Skills(ctx context.Context, repo string) ([]SkillChoice, error) {
	if s.opts.SkillRoots == nil {
		return nil, nil
	}
	cfg, err := s.opts.Config(repo)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	c, err := skills.Discover(s.opts.SkillRoots(repo), cfg.Skills.AllowShell)
	if err != nil {
		return nil, fmt.Errorf("list skills: %w", err)
	}
	out := make([]SkillChoice, 0, len(c.Skills))
	for _, sk := range c.Skills {
		out = append(out, SkillChoice{Name: sk.Name, Description: sk.Description})
	}
	slices.SortFunc(out, func(a, b SkillChoice) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// maxFileChoices — сколько путей отдаётся подсказке: дальше окно ищет медленно.
const maxFileChoices = 50000

// Files — файлы рабочей копии repo для подсказки после «@»: отслеживаемые и новые,
// без игнорируемых и файлов секретов, по имени.
func (s *Service) Files(ctx context.Context, repo string) ([]string, error) {
	st, err := gitx.StateOf(ctx, repo)
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	if st == gitx.StateMissing || st == gitx.StateOutside {
		all, err := files.Walk(ctx, repo, maxFileChoices)
		if err != nil {
			return nil, fmt.Errorf("list files: %w", err)
		}
		return slices.DeleteFunc(all, tools.IsSecret), nil
	}
	res, err := gitx.Run(ctx, repo, gitx.WorktreeEnv(), nil, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if res.ExitCode > 0 {
		return nil, fmt.Errorf("list files: %s", strings.TrimSpace(string(res.Stderr)))
	}
	if err != nil {
		return nil, fmt.Errorf("list files: %w", err)
	}
	var out []string
	for name := range strings.SplitSeq(string(res.Stdout), "\x00") {
		if name == "" || tools.IsSecret(name) {
			continue
		}
		if out = append(out, name); len(out) == maxFileChoices {
			break
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}
