package config

import (
	"net/url"
	"strings"
	"testing"
)

// Сценарии stand-profiles (chat-any-model): профиль модели по API.

const glmProfile = `profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
    family: glm
`

func TestAPIProfileDefaults(t *testing.T) {
	g, r := writeLayers(t, glmProfile, "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	p := cfg.Profiles["glm"]
	if p.Format != FormatAnthropic || p.Lane != LanePaid {
		t.Fatalf("format %q lane %q, want anthropic and paid", p.Format, p.Lane)
	}
}

func TestAPIProfileErrors(t *testing.T) {
	cases := map[string]struct {
		yaml string
		want []string
	}{
		"нет модели": {`profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    family: glm
`, []string{"glm", "model"}},
		"нет адреса": {`profiles:
  glm:
    kind: api
    model: glm-5
    family: glm
`, []string{"glm", "base_url"}},
		"неизвестный формат": {`profiles:
  gpt:
    kind: api
    base_url: https://api.openai.com/v1
    model: gpt-5
    format: responses
`, []string{"gpt", "responses"}},
		"формат у стенда": {`profiles:
  basalt:
    kind: local_stand
    base_url: http://127.0.0.1:8004
    format: openai
`, []string{"basalt", "format"}},
		"исполнитель у профиля API": {`profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
    executor: native
`, []string{"glm", "executor"}},
		"исполнитель cli у профиля API": {`profiles:
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
    executor: cli
`, []string{"glm", "executor"}},
		"платная роль":          {glmProfile + "default_paid: glm\n", []string{"default_paid", "glm"}},
		"локальная роль":        {strings.Replace(glmProfile, "family: glm", "family: glm\n    lane: free", 1) + "default_local: glm\n", []string{"default_local", "glm"}},
		"роль режима":           {glmProfile + "modes:\n  quality:\n    paid: glm\n", []string{"modes.quality.paid", "glm"}},
		"локальная роль режима": {strings.Replace(glmProfile, "family: glm", "family: glm\n    lane: free", 1) + "modes:\n  cheap:\n    local: glm\n", []string{"modes.cheap.local", "glm"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			g, r := writeLayers(t, c.yaml, "")
			_, err := Load(g, r)
			if err == nil {
				t.Fatal("load passed")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
}

func TestAPIProfileOrchestrator(t *testing.T) {
	g, r := writeLayers(t, glmProfile+"modes:\n  balanced:\n    orchestrator: glm\n", "")
	if _, err := Load(g, r); err != nil {
		t.Fatalf("load: %v", err)
	}
}

func TestAPIProfileInRepoLayer(t *testing.T) {
	g, r := writeLayers(t, "", "profiles:\n  cheap:\n    kind: api\n    base_url: https://example.com/v1\n    model: m\n    format: openai\n")
	_, err := Load(g, r)
	if err == nil || !strings.Contains(err.Error(), "cheap") || !strings.Contains(err.Error(), "shared config") {
		t.Fatalf("error %v", err)
	}
}

func TestAPIProfileOwnServerFree(t *testing.T) {
	g, r := writeLayers(t, `profiles:
  ollama:
    kind: api
    format: openai
    base_url: http://127.0.0.1:11434/v1
    model: qwen3
    lane: free
`, "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if p := cfg.Profiles["ollama"]; p.Lane != LaneFree || p.Format != FormatOpenAI {
		t.Fatalf("lane %q format %q", p.Lane, p.Format)
	}
}

func TestOrigin(t *testing.T) {
	cases := map[string]string{
		"https://API.Z.ai/api/anthropic":                          "https://api.z.ai",
		"http://127.0.0.1:11434/v1":                               "http://127.0.0.1:11434",
		"https://openrouter.ai/api/v1/":                           "https://openrouter.ai",
		"https://api.anthropic.com:443":                           "https://api.anthropic.com:443",
		" https://api.openai.com/v1 ":                             "https://api.openai.com",
		"HTTPS://generativelanguage.googleapis.com/v1beta/openai": "https://generativelanguage.googleapis.com",
	}
	for in, want := range cases {
		got, err := Origin(in)
		if err != nil || got != want {
			t.Errorf("Origin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "api.z.ai", "ftp://x", "http://u:p@host"} {
		if _, err := Origin(bad); err == nil {
			t.Errorf("Origin(%q) passed", bad)
		}
	}
}

// opencode-go, «Добавление модели»: адрес и формат сервиса, семейство пользователь вписывает сам.
func TestOCGoAPIService(t *testing.T) {
	for _, s := range APIServices() {
		if s.ID == "opencode-go" {
			want := APIService{ID: "opencode-go", Name: "OpenCode Go", BaseURL: "https://opencode.ai/inference/go/anthropic", Format: FormatAnthropic}
			if s != want {
				t.Fatalf("service %+v", s)
			}
			return
		}
	}
	t.Fatal("no service opencode-go")
}

func TestAPIServices(t *testing.T) {
	list := APIServices()
	if len(list) < 7 {
		t.Fatalf("services: %d", len(list))
	}
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s.ID] || s.ID == "" || s.Name == "" {
			t.Errorf("bad service %+v", s)
		}
		seen[s.ID] = true
		if s.Format != FormatAnthropic && s.Format != FormatOpenAI {
			t.Errorf("%s: format %q", s.ID, s.Format)
		}
		if u, err := url.Parse(s.BaseURL); err != nil || u.Scheme != "https" || u.Host == "" {
			t.Errorf("%s: base_url %q", s.ID, s.BaseURL)
		}
	}
	for _, id := range []string{"anthropic", "zai", "deepseek", "moonshot", "openai", "gemini", "openrouter", "opencode-go"} {
		if !seen[id] {
			t.Errorf("no service %s", id)
		}
	}
}

// Роль без default_* берётся первым по имени профилем полосы, и профиль api
// им не становится, даже если он первый.
func TestAPIProfileNotImplicitRole(t *testing.T) {
	g, r := writeLayers(t, `profiles:
  aollama:
    kind: api
    format: openai
    base_url: http://127.0.0.1:11434/v1
    model: qwen3
    lane: free
  basalt:
    kind: local_stand
    base_url: http://127.0.0.1:8004
    model: qwen
  glm:
    kind: api
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
  sonnet:
    kind: claude_sub
    model: sonnet
`, "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	for _, name := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		m, err := cfg.Mode(name)
		if err != nil {
			t.Fatal(err)
		}
		if m.Local != "basalt" || m.Paid != "sonnet" {
			t.Errorf("%s: local %q paid %q, want basalt and sonnet", name, m.Local, m.Paid)
		}
	}
}
