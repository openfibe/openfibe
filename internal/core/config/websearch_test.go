package config

import (
	"strings"
	"testing"
)

// Сценарии stand-profiles (chat-web): поле профиля web_search.

func TestProfileWebSearchSet(t *testing.T) {
	g, r := writeLayers(t, glmProfile+"    web_search: true\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if ws := cfg.Profiles["glm"].WebSearch; ws == nil || !*ws {
		t.Fatalf("web_search %v, want true", ws)
	}
}

func TestProfileWebSearchUnset(t *testing.T) {
	g, r := writeLayers(t, glmProfile, "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.Profiles["glm"].WebSearch != nil {
		t.Fatal("web_search must stay unset")
	}
}

func TestProfileWebSearchClaudeOff(t *testing.T) {
	g, r := writeLayers(t, "profiles:\n  opus:\n    kind: claude_sub\n    web_search: false\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if ws := cfg.Profiles["opus"].WebSearch; ws == nil || *ws {
		t.Fatalf("web_search %v, want false", ws)
	}
}

func TestProfileWebSearchInvalid(t *testing.T) {
	g, r := writeLayers(t, glmProfile+"    web_search: maybe\n", "")
	_, err := Load(g, r)
	if err == nil || !strings.Contains(err.Error(), "glm") || !strings.Contains(err.Error(), "web_search") {
		t.Fatalf("error %v", err)
	}
}

// «Поиск только там, где он есть»: стенд, формат openai и чужая программа.
func TestProfileWebSearchRefused(t *testing.T) {
	for name, y := range map[string]string{
		"стенд":           "profiles:\n  basalt:\n    kind: local_stand\n    base_url: http://127.0.0.1:8004\n    web_search: true\n",
		"формат openai":   "profiles:\n  gpt:\n    kind: api\n    format: openai\n    base_url: https://api.openai.com/v1\n    model: gpt-5\n    web_search: true\n",
		"чужая программа": "profiles:\n  codex:\n    kind: cli_template\n    program: /opt/codex\n    lane: paid\n    web_search: true\n",
	} {
		t.Run(name, func(t *testing.T) {
			g, r := writeLayers(t, y, "")
			_, err := Load(g, r)
			if err == nil || !strings.Contains(err.Error(), "web_search is available only for Claude and kind api with format anthropic") {
				t.Fatalf("error %v", err)
			}
		})
	}
	// Выключить можно у любого профиля.
	g, r := writeLayers(t, "profiles:\n  basalt:\n    kind: local_stand\n    base_url: http://127.0.0.1:8004\n    web_search: false\n", "")
	if _, err := Load(g, r); err != nil {
		t.Fatalf("web_search false: %v", err)
	}
}
