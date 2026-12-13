package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а local-lane-stays-local: полоса профиля (design §2–§3).

func TestProfileLane(t *testing.T) {
	const stand = "    kind: local_stand\n    base_url: http://127.0.0.1:1\n"
	for _, tc := range []struct {
		name, yaml string
		want       map[string]Lane
		errs       []string
	}{
		{"подписочный бесплатный", "profiles:\n  sonnet:\n    kind: claude_sub\n    lane: free\n", nil, []string{"profile sonnet", "claude_sub", "lane must be paid"}},
		{"api бесплатный", "profiles:\n  remote:\n    kind: api\n    base_url: http://127.0.0.1:1/v1\n    model: m\n    lane: free\n", map[string]Lane{"remote": LaneFree}, nil},
		{"своя program подписочного", "profiles:\n  sonnet:\n    kind: claude_sub\n    program: /opt/claude\n    lane: free\n", nil, []string{"profile sonnet", "lane must be paid"}},
		{"опечатка в виде", "profiles:\n  basalt:\n    kind: local-stand\n    lane: free\n", nil, []string{"profile basalt", "local-stand"}},
		{"вид не задан", "profiles:\n  basalt:\n    lane: free\n", nil, []string{"profile basalt", "lane must be paid"}},
		{"неизвестная полоса", "profiles:\n  basalt:\n" + stand + "    lane: cheap\n", nil, []string{"profile basalt", "cheap"}},
		{"неизвестная полоса платного", "profiles:\n  sonnet:\n    kind: claude_sub\n    lane: Paid\n", nil, []string{"profile sonnet", "Paid"}},
		{"полоса не задана", "profiles:\n  basalt:\n" + stand + "  sonnet:\n    kind: claude_sub\n  own:\n    kind: cli_template\n    program: /opt/agent\n",
			map[string]Lane{"basalt": LaneFree, "sonnet": LanePaid, "own": LanePaid}, nil},
		{"своя программа", "profiles:\n  own:\n    kind: cli_template\n    program: /opt/agent\n    lane: free\n", map[string]Lane{"own": LaneFree}, nil},
		{"шаблон без программы", "profiles:\n  own:\n    kind: cli_template\n    lane: free\n", nil, []string{"profile own", "lane must be paid"}},
		{"заданные полосы", "default_local: basalt\nprofiles:\n  basalt:\n" + stand + "    lane: free\n  remote:\n" + stand + "    lane: paid\n",
			map[string]Lane{"basalt": LaneFree, "remote": LanePaid}, nil},
		{"платный сервер — локальный по умолчанию", "default_local: remote\nprofiles:\n  remote:\n" + stand + "    lane: paid\n", nil, []string{"default_local", "remote", "paid"}},
		{"подписка — локальный по умолчанию", "default_local: sonnet\nprofiles:\n  sonnet:\n    kind: claude_sub\n", nil, []string{"default_local", "sonnet"}},
		{"профиля по умолчанию нет", "default_local: nowhere\nprofiles:\n  basalt:\n" + stand, map[string]Lane{"basalt": LaneFree}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadGlobal(t, tc.yaml)
			if len(tc.errs) > 0 {
				if err == nil {
					t.Fatalf("нужна ошибка с %q", tc.errs)
				}
				for _, want := range tc.errs {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("в ошибке %q нет %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			for name, lane := range tc.want {
				if got := cfg.Profiles[name].Lane; got != lane {
					t.Errorf("%s: lane = %q, ожидали %q", name, got, lane)
				}
			}
		})
	}
}

func lanetLayers(t *testing.T, global, repo string) (*Config, error) {
	t.Helper()
	g, r := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(g, "profiles.yaml"), []byte(global), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(r, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, ".fibe", "profiles.yaml"), []byte(repo), 0o644); err != nil {
		t.Fatal(err)
	}
	return Load(g, r)
}

// default_local проверяется после слияния слоёв: профиль и ссылка на него бывают в разных.
func TestDefaultLocalLaneAcrossLayers(t *testing.T) {
	const global = "default_local: basalt\nprofiles:\n  basalt:\n    kind: local_stand\n    lane: free\n  sonnet:\n    kind: claude_sub\n    lane: paid\n"
	if _, err := lanetLayers(t, global, "default_local: sonnet\n"); err == nil ||
		!strings.Contains(err.Error(), "default_local") || !strings.Contains(err.Error(), "sonnet") {
		t.Fatalf("платный default_local репозитория: %v", err)
	}
	// Ссылка общего слоя исправлена репозиторием — ошибки нет.
	cfg, err := lanetLayers(t, strings.Replace(global, "default_local: basalt", "default_local: sonnet", 1), "default_local: basalt\n")
	if err != nil || cfg.DefaultLocal != "basalt" {
		t.Fatalf("исправленный default_local: %v", err)
	}
	// Репозиторий подменил сам профиль платным.
	if _, err := lanetLayers(t, global, "profiles:\n  basalt:\n    kind: claude_sub\n"); err == nil || !strings.Contains(err.Error(), "default_local") {
		t.Fatalf("подменённый профиль: %v", err)
	}
}

// Примеры из репозитория загружаются.
func TestExampleProfilesLoad(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "..", "examples", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("примеры не найдены: %v", err)
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := loadGlobal(t, string(data)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}
