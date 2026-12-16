package config

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// codex-subscription 3.1: судья и планировщик режима (spec run-modes).

const jpProfiles = `default_local: stand
default_paid: claude-sonnet
profiles:
  stand:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:8004
  claude-sonnet:
    kind: claude_sub
    family: claude
    lane: paid
    model: sonnet
  claude-opus:
    kind: claude_sub
    family: claude
    lane: paid
    model: opus
  qwen-judge:
    kind: claude_sub
    family: qwen
    lane: paid
    model: x
  qwen-upper:
    kind: claude_sub
    family: Qwen
    lane: paid
    model: x
  gpt:
    kind: codex_sub
    lane: paid
  api-judge:
    kind: api
    lane: paid
    base_url: http://127.0.0.1:9000
    model: x
`

func jpLoad(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), jpProfiles+"modes:\n"+extra)
	return Load(global, "")
}

// Сценарий «GPT судит, Claude пишет»: планировщик и судья на gpt, остальное на paid.
func TestModesJudgePlannerGPTJudgesClaudeWrites(t *testing.T) {
	cfg, err := jpLoad(t, "  quality:\n    paid: claude-opus\n    planner: gpt\n    judge: gpt\n")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeQuality)
	if m.Paid != "claude-opus" || m.JudgeProfile() != "gpt" || m.PlannerProfile() != "gpt" {
		t.Fatalf("%+v", m)
	}
}

// Сценарий «Планировщик у cheap»: планировщик на gpt, судьи у cheap нет.
func TestModesPlannerUnderCheap(t *testing.T) {
	cfg, err := jpLoad(t, "  cheap:\n    planner: gpt\n")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeCheap)
	if m.PlannerProfile() != "gpt" || m.Paid != "claude-sonnet" || m.JudgeProfile() != "claude-sonnet" {
		t.Fatalf("%+v", m)
	}
	// У cheap одно семейство планировщика допустимо: код он не проверяет.
	if _, err := jpLoad(t, "  cheap:\n    planner: qwen-judge\n"); err != nil {
		t.Fatal(err)
	}
}

// Сценарий «Роль без отдельного профиля»: без planner действует платный профиль.
func TestModesJudgeWithoutPlannerFallsBackToPaid(t *testing.T) {
	cfg, err := jpLoad(t, "  balanced:\n    judge: gpt\n")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeBalanced)
	if m.JudgeProfile() != "gpt" || m.PlannerProfile() != m.Paid {
		t.Fatalf("%+v", m)
	}
}

// Режим без новых ключей: прежний JSON и прежние действующие роли.
func TestModesNoNewKeysKeepsOldJSON(t *testing.T) {
	cfg, err := jpLoad(t, "  balanced:\n    paid: claude-opus\n")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeBalanced)
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"name":"balanced","local":"stand","paid":"claude-opus","candidates":3,"max_paid_calls":5,"probes":"auto"}`; string(data) != want {
		t.Errorf("json = %s, want %s", data, want)
	}
	if m.JudgeProfile() != "claude-opus" || m.PlannerProfile() != "claude-opus" {
		t.Errorf("%+v", m)
	}
	// Без заданного paid действует default_paid.
	cfg, err = jpLoad(t, "")
	if err != nil {
		t.Fatal(err)
	}
	m = modeOf(t, cfg, ModeBalanced)
	if m.JudgeProfile() != "claude-sonnet" || m.PlannerProfile() != "claude-sonnet" {
		t.Errorf("%+v", m)
	}
}

func TestModesJudgePlannerRejected(t *testing.T) {
	for _, c := range []struct {
		name, yaml string
		want       []string
	}{
		{"судья семейства кандидатов", "  balanced:\n    judge: qwen-judge\n", []string{"modes.balanced", "stand", "qwen-judge", "same family"}},
		{"семейство другим регистром", "  quality:\n    judge: qwen-upper\n", []string{"modes.quality", "stand", "qwen-upper", "same family"}},
		{"бесплатный судья", "  balanced:\n    judge: stand\n", []string{"modes.balanced.judge", "paid"}},
		{"бесплатный планировщик", "  quality:\n    planner: stand\n", []string{"modes.quality.planner", "paid"}},
		{"профиль api судьёй", "  quality:\n    judge: api-judge\n", []string{"modes.quality.judge", "api-judge"}},
		{"профиль api планировщиком", "  cheap:\n    planner: api-judge\n", []string{"modes.cheap.planner", "api-judge"}},
		{"судья у cheap", "  cheap:\n    judge: gpt\n", []string{"modes.cheap.judge"}},
		{"неизвестный судья", "  quality:\n    judge: nope\n", []string{"modes.quality.judge", "nope"}},
		{"неизвестный планировщик", "  balanced:\n    planner: nope\n", []string{"modes.balanced.planner", "nope"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := jpLoad(t, c.yaml)
			if err == nil {
				t.Fatal("loaded")
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q has no %q", err, w)
				}
			}
		})
	}
}
