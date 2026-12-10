package config

import (
	"strings"
	"testing"
)

// Зонд: слой репозитория заменяет профиль целиком — проверка идёт по слою.
func TestProbe06RepoLayerReplacesLane(t *testing.T) {
	const global = "default_local: basalt\nprofiles:\n  basalt:\n    kind: local_stand\n    lane: free\n"
	_, err := lanetLayers(t, global, "profiles:\n  basalt:\n    kind: claude_sub\n    lane: free\n")
	if err == nil || !strings.Contains(err.Error(), "profile basalt") || !strings.Contains(err.Error(), "lane must be paid") {
		t.Fatalf("ошибка слоя: %v", err)
	}
	cfg, err := lanetLayers(t, global, "profiles:\n  basalt:\n    kind: local_stand\n    base_url: http://127.0.0.1:2\n")
	if err != nil || cfg.Profiles["basalt"].Lane != LaneFree {
		t.Fatalf("local_stand без lane: %v, %q", err, cfg.Profiles["basalt"].Lane)
	}
}
