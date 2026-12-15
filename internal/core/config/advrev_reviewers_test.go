package config

// advisory-reviewers 1.1–1.2: параметр modes.<режим>.reviewers (дельты run-modes
// и stand-profiles).

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const advrevProfiles = `default_local: stand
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
  glm:
    kind: api
    family: glm
    base_url: https://api.z.ai/api/anthropic
    model: glm-5
  glm-air:
    kind: api
    family: glm
    base_url: https://api.z.ai/api/anthropic
    model: glm-air
  gemini:
    kind: api
    family: gemini
    base_url: https://generativelanguage.googleapis.com/v1beta/openai
    model: gemini-3
    format: openai
  deepseek:
    kind: api
    family: deepseek
    base_url: https://api.deepseek.com/anthropic
    model: deepseek-chat
  kimi:
    kind: api
    family: kimi
    base_url: https://api.moonshot.ai/anthropic
    model: kimi-k2
  qwenbox:
    kind: api
    family: Qwen
    base_url: http://127.0.0.1:9/v1
    model: qwen
    format: openai
  router:
    kind: api
    base_url: https://openrouter.ai/api/v1
    model: some-model
    format: openai
`

// Проверка ревьюеров при загрузке (spec run-modes): предел, неизвестный профиль,
// семейство, совпадение с семейством платного профиля.
func TestModesReviewersLoad(t *testing.T) {
	cases := []struct {
		name, yaml string
		want       []string
		ok         bool
	}{
		{"два ревьюера одного семейства", "modes:\n  balanced:\n    reviewers: [glm, glm-air]\n", []string{"modes.balanced.reviewers", "glm-air", "glm"}, false},
		{"ревьюер семейства кандидатов", "modes:\n  balanced:\n    reviewers: [qwenbox]\n", []string{"modes.balanced.reviewers", "qwenbox"}, false},
		{"ревьюер без семейства", "modes:\n  balanced:\n    reviewers: [router]\n", []string{"modes.balanced.reviewers", "router", "family"}, false},
		{"четыре ревьюера", "modes:\n  quality:\n    reviewers: [glm, gemini, deepseek, kimi]\n", []string{"modes.quality.reviewers", "3"}, false},
		{"неизвестный профиль", "modes:\n  quality:\n    reviewers: [nope]\n", []string{"modes.quality.reviewers", "nope"}, false},
		{"ревьюеры у cheap", "modes:\n  cheap:\n    reviewers: [glm]\n", []string{"modes.cheap.reviewers"}, false},
		{"семейство платного профиля", "modes:\n  balanced:\n    reviewers: [claude-sonnet]\n", nil, true},
		{"профиль api ревьюером", "modes:\n  balanced:\n    reviewers: [glm]\n", nil, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g, r := writeLayers(t, advrevProfiles+c.yaml, "")
			_, err := Load(g, r)
			if c.ok {
				if err != nil {
					t.Fatalf("load: %v", err)
				}
				return
			}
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

// Сценарий «Ревьюеры режима»: качество получает список в порядке конфига,
// прочим режимам ревьюеров нет.
func TestModesReviewersPerMode(t *testing.T) {
	g, r := writeLayers(t, advrevProfiles+"modes:\n  quality:\n    reviewers: [glm, gemini]\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	q := modeOf(t, cfg, ModeQuality)
	if !slices.Equal(q.Reviewers, []string{"glm", "gemini"}) {
		t.Errorf("quality reviewers = %v", q.Reviewers)
	}
	if b := modeOf(t, cfg, ModeBalanced); len(b.Reviewers) != 0 {
		t.Errorf("balanced reviewers = %v, want none", b.Reviewers)
	}
	if c := modeOf(t, cfg, ModeCheap); len(c.Reviewers) != 0 {
		t.Errorf("cheap reviewers = %v, want none", c.Reviewers)
	}
}

// Сценарий «Пустой список ревьюеров»: загрузка проходит, режим ведёт себя
// как без параметра.
func TestModesReviewersEmptyList(t *testing.T) {
	g, r := writeLayers(t, advrevProfiles+"modes:\n  balanced:\n    reviewers: []\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	if m := modeOf(t, cfg, ModeBalanced); len(m.Reviewers) != 0 {
		t.Errorf("reviewers = %v, want none", m.Reviewers)
	}
}

// Mode() возвращает копию среза: вызвавший обнуляет его, конфиг не портится.
func TestModesReviewersSliceCopy(t *testing.T) {
	g, r := writeLayers(t, advrevProfiles+"modes:\n  quality:\n    reviewers: [glm, gemini]\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeQuality)
	m.Reviewers[0] = "hacked"
	m.Reviewers = nil
	if !slices.Equal(cfg.Modes.Quality.Reviewers, []string{"glm", "gemini"}) {
		t.Fatalf("config slice corrupted: %v", cfg.Modes.Quality.Reviewers)
	}
	if again := modeOf(t, cfg, ModeQuality); !slices.Equal(again.Reviewers, []string{"glm", "gemini"}) {
		t.Errorf("after copy mutation: %v", again.Reviewers)
	}
}

// json-теги: без ревьюеров ключа в JSON режима нет, с ревьюерами — список.
func TestModeReviewersJSON(t *testing.T) {
	m := Mode{Name: ModeBalanced}
	b, err := json.Marshal(m)
	if err != nil || strings.Contains(string(b), "reviewers") {
		t.Errorf("empty: %s %v", b, err)
	}
	m.Reviewers = []string{"glm"}
	b, err = json.Marshal(m)
	if err != nil || !strings.Contains(string(b), `"reviewers":["glm"]`) {
		t.Errorf("set: %s %v", b, err)
	}
}

// Config.Uses и DeleteProfile называют modes.<режим>.reviewers (спека
// app-settings «Удаление занятого профиля»).
func TestModesReviewersUsesAndDelete(t *testing.T) {
	g, r := writeLayers(t, advrevProfiles+"modes:\n  balanced:\n    reviewers: [glm]\n", "")
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Uses("glm"); !slices.Equal(got, []string{"modes.balanced.reviewers"}) {
		t.Errorf("Uses = %v", got)
	}
	if got := Describe(g, "").Uses("glm"); !slices.Contains(got, "modes.balanced.reviewers") {
		t.Errorf("Describe Uses = %v", got)
	}
	f, err := ReadFile(GlobalPath(g))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteProfile(g, "", false, f.Version, "glm"); err == nil ||
		!strings.Contains(err.Error(), "modes.balanced.reviewers") {
		t.Errorf("DeleteProfile = %v", err)
	}
}

// Save пишет список ревьюеров и убирает ключ: правка проходит проверку
// загрузчика вместе с прочими слоями.
func TestModesReviewersSave(t *testing.T) {
	g, r := writeLayers(t, advrevProfiles, "")
	f, err := ReadFile(GlobalPath(g))
	if err != nil {
		t.Fatal(err)
	}
	f, err = Save(g, r, false, f.Version, []Edit{{Key: []string{"modes", "balanced", "reviewers"}, Value: []string{"glm", "gemini"}}})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Modes.Balanced.Reviewers; !slices.Equal(got, []string{"glm", "gemini"}) {
		t.Fatalf("after save: %v", got)
	}
	if _, err := Save(g, r, false, f.Version, []Edit{{Key: []string{"modes", "balanced", "reviewers"}, Delete: true}}); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(g, r)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Modes.Balanced; got != nil && len(got.Reviewers) != 0 {
		t.Errorf("after delete: %v", got)
	}
}
