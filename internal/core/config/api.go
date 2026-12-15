package config

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// Профиль модели по API (chat-any-model): ведёт только диалог приложения.

// APIService — готовый сервис для формы профиля API.
type APIService struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	Format  string `json:"format"`
	// Family — семейство моделей сервиса; "" — у сервиса разные семейства.
	Family string `json:"family,omitempty"`
}

// APIServices — готовые сервисы (design §1). Сервисы с API Anthropic идут в
// формате anthropic: рассуждения там возвращаются модели блоком thinking.
func APIServices() []APIService {
	return []APIService{
		{ID: "anthropic", Name: "Anthropic", BaseURL: "https://api.anthropic.com", Format: FormatAnthropic, Family: "claude"},
		{ID: "zai", Name: "Z.ai (GLM)", BaseURL: "https://api.z.ai/api/anthropic", Format: FormatAnthropic, Family: "glm"},
		{ID: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/anthropic", Format: FormatAnthropic, Family: "deepseek"},
		{ID: "moonshot", Name: "Moonshot (Kimi)", BaseURL: "https://api.moonshot.ai/anthropic", Format: FormatAnthropic, Family: "kimi"},
		{ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Format: FormatOpenAI, Family: "gpt"},
		{ID: "gemini", Name: "Google Gemini", BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", Format: FormatOpenAI, Family: "gemini"},
		{ID: "opencode-go", Name: "OpenCode Go", BaseURL: "https://opencode.ai/inference/go/anthropic", Format: FormatAnthropic},
		{ID: "openrouter", Name: "OpenRouter", BaseURL: "https://openrouter.ai/api/v1", Format: FormatOpenAI},
	}
}

// Origin — схема, хост и порт адреса в нижнем регистре: ключ хранилища ключей API.
func Origin(baseURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("the address is not a valid http or https URL")
	}
	if u.User != nil {
		return "", errors.New("the address must not contain a user name or password")
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), nil
}

// FormatOf — формат API профиля; пустое поле — anthropic.
func (p Profile) FormatOf() string {
	if p.Format == "" {
		return FormatAnthropic
	}
	return p.Format
}

// checkAPIProfile проверяет поля профиля API и формат у прочих видов;
// у API пустой формат становится anthropic.
func checkAPIProfile(name string, p *Profile) error {
	if p.Kind != KindAPI {
		if p.Format != "" {
			return fmt.Errorf("profile %s: format is set only for kind api", name)
		}
		return nil
	}
	switch p.Format {
	case "":
		p.Format = FormatAnthropic
	case FormatAnthropic, FormatOpenAI:
	default:
		return fmt.Errorf("profile %s: unknown format %q (allowed: %s, %s)", name, p.Format, FormatAnthropic, FormatOpenAI)
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		return fmt.Errorf("profile %s: kind api needs base_url", name)
	}
	if strings.TrimSpace(p.Model) == "" {
		return fmt.Errorf("profile %s: kind api needs model", name)
	}
	if p.Executor != "" {
		return fmt.Errorf("profile %s: kind api leads only a chat, executor is not used", name)
	}
	return nil
}

// checkAPIRoles: профиль API не роль роя (design §1).
func checkAPIRoles(c *Config) error {
	isAPI := func(name string) bool { p, ok := c.Profiles[name]; return ok && p.Kind == KindAPI }
	roles := []struct{ key, name string }{{"default_local", c.DefaultLocal}, {"default_paid", c.DefaultPaid}}
	for _, mode := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		if s := c.Modes.get(mode); s != nil {
			roles = append(roles, struct{ key, name string }{"modes." + mode + ".local", s.Local}, struct{ key, name string }{"modes." + mode + ".paid", s.Paid})
		}
	}
	for _, r := range roles {
		if r.name != "" && isAPI(r.name) {
			return fmt.Errorf("%s names profile %s of kind api, it can only lead a chat or review", r.key, r.name)
		}
	}
	return nil
}
