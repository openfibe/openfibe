package chat_test

import (
	"context"
	"os"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарии stand-profiles (chat-web): умолчание поиска по виду профиля и адресу.
func TestModelChoicesWebSearch(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtOK)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	on, off := true, false
	e := chtNew(t, st, func(o *chat.Options) { o.Claude = exe })
	e.load = func(string) (*config.Config, error) {
		return &config.Config{Profiles: map[string]config.Profile{
			"local":     {Kind: config.KindLocalStand, BaseURL: st.url},
			"opus":      {Kind: config.KindClaudeSub, Lane: config.LanePaid},
			"opusoff":   {Kind: config.KindClaudeSub, Lane: config.LanePaid, WebSearch: &off},
			"anthropic": {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: "https://API.anthropic.com", Model: "claude-haiku-5-5", Lane: config.LanePaid},
			"glm":       {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: "https://api.z.ai/api/anthropic", Model: "glm-5", Lane: config.LanePaid},
			"glmon":     {Kind: config.KindAPI, Format: config.FormatAnthropic, BaseURL: "https://api.z.ai/api/anthropic", Model: "glm-5", Lane: config.LanePaid, WebSearch: &on},
			"gpt":       {Kind: config.KindAPI, Format: config.FormatOpenAI, BaseURL: "https://api.openai.com/v1", Model: "gpt-5", Lane: config.LanePaid},
		}}, nil
	}
	e.restart()
	got, err := e.svc.Models(context.Background(), e.root)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"local": false, "opus": true, "opusoff": false, "anthropic": true, "glm": false, "glmon": true, "gpt": false}
	if len(got) != len(want) {
		t.Fatalf("модели: %+v", got)
	}
	for _, c := range got {
		if c.WebSearch != want[c.Name] {
			t.Errorf("%s: поиск %v, ждали %v", c.Name, c.WebSearch, want[c.Name])
		}
	}
}
