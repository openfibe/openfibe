package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// add-gui 3.0: раздел modes (spec run-modes).

const modesProfiles = `default_local: stand
default_paid: claude-sonnet
profiles:
  stand:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:8004
  stand2:
    kind: local_stand
    family: qwen
    lane: free
    base_url: http://127.0.0.1:8005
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
  qwen-paid:
    kind: claude_sub
    family: qwen
    lane: paid
    model: x
`

func modesLoad(t *testing.T, extra string) (*Config, error) {
	t.Helper()
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), modesProfiles+extra)
	return Load(global, "")
}

func modeOf(t *testing.T, cfg *Config, name string) Mode {
	t.Helper()
	m, err := cfg.Mode(name)
	if err != nil {
		t.Fatalf("Mode(%s): %v", name, err)
	}
	return m
}

// Раздела нет: 2 / 3 / 3 кандидата, потолки fibe do 1 / 5 / 8, у fibe run 0 / 4 / 7.
func TestModesAbsent(t *testing.T) {
	cfg, err := modesLoad(t, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name        string
		n, do, run  int
		probes      string
		local, paid string
	}{
		{ModeCheap, 2, 1, 0, "", "stand", "claude-sonnet"},
		{ModeBalanced, 3, 5, 4, ProbesAuto, "stand", "claude-sonnet"},
		{ModeQuality, 3, 8, 7, ProbesAlways, "stand", "claude-sonnet"},
	} {
		m := modeOf(t, cfg, c.name)
		if m.Candidates != c.n || m.MaxPaidCalls != c.do || m.RunCeiling() != c.run || m.Probes != c.probes || m.Local != c.local || m.Paid != c.paid || m.Orchestrator != "" {
			t.Errorf("%s: %+v (ceiling run %d)", c.name, m, m.RunCeiling())
		}
	}
	// Тот же ответ у nil: прогоны без конфига в тестах.
	var none *Config
	if m := modeOf(t, none, ModeBalanced); m.Candidates != 3 || m.MaxPaidCalls != 5 {
		t.Errorf("nil: %+v", m)
	}
	if _, err := cfg.Mode("turbo"); err == nil {
		t.Error("unknown mode accepted")
	}
}

// Без default_local и default_paid — первый по имени профиль своей полосы.
func TestModesDefaultProfilesByName(t *testing.T) {
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), "profiles:"+strings.SplitN(modesProfiles, "profiles:", 2)[1])
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	m := modeOf(t, cfg, ModeBalanced)
	if m.Local != "stand" || m.Paid != "claude-opus" {
		t.Fatalf("%+v", m)
	}
}

// Другая платная модель для quality; потолок balanced 4 даёт fibe run 3.
func TestModesConfigured(t *testing.T) {
	cfg, err := modesLoad(t, `modes:
  quality:
    paid: claude-opus
    candidates: 1
    orchestrator: claude-opus
  balanced:
    max_paid_calls: 4
    probes: always
  cheap:
    local: stand2
    paid: claude-opus
`)
	if err != nil {
		t.Fatal(err)
	}
	q := modeOf(t, cfg, ModeQuality)
	if q.Paid != "claude-opus" || q.Candidates != 1 || q.Orchestrator != "claude-opus" || q.MaxPaidCalls != 8 || q.Local != "stand" {
		t.Errorf("quality: %+v", q)
	}
	b := modeOf(t, cfg, ModeBalanced)
	if b.Paid != "claude-sonnet" || b.MaxPaidCalls != 4 || b.RunCeiling() != 3 || b.Probes != ProbesAlways || b.Candidates != 3 {
		t.Errorf("balanced: %+v", b)
	}
	c := modeOf(t, cfg, ModeCheap)
	if c.Local != "stand2" || c.Paid != "claude-opus" || c.MaxPaidCalls != 1 || c.RunCeiling() != 0 {
		t.Errorf("cheap: %+v", c)
	}
}

func TestModesCandidateLimit(t *testing.T) {
	for _, name := range []string{ModeCheap, ModeBalanced, ModeQuality} {
		t.Run(name, func(t *testing.T) {
			prefix := "modes:\n  " + name + ":\n    candidates: "
			cfg, err := modesLoad(t, prefix+"8\n")
			if err != nil {
				t.Fatal(err)
			}
			if got := modeOf(t, cfg, name).Candidates; got != 8 {
				t.Errorf("candidates = %d, want 8", got)
			}
			_, err = modesLoad(t, prefix+"9\n")
			if err == nil || !strings.Contains(err.Error(), "modes."+name+".candidates") || !strings.Contains(err.Error(), "1–8") {
				t.Errorf("candidates: 9: %v", err)
			}
		})
	}
}

func TestModesRejected(t *testing.T) {
	for _, c := range []struct {
		name, yaml string
		want       []string
	}{
		{"одно семейство", "modes:\n  balanced:\n    paid: qwen-paid\n", []string{"modes.balanced", "stand", "qwen-paid", "same family"}},
		{"одно семейство quality", "modes:\n  quality:\n    local: stand2\n    paid: qwen-paid\n", []string{"modes.quality", "stand2", "qwen-paid"}},
		{"платные кандидаты", "modes:\n  cheap:\n    local: claude-opus\n", []string{"modes.cheap.local", "claude-opus", "paid lane"}},
		{"неизвестный профиль", "modes:\n  quality:\n    paid: nope\n", []string{"modes.quality.paid", "nope"}},
		{"неизвестный оркестратор", "modes:\n  balanced:\n    orchestrator: nope\n", []string{"modes.balanced.orchestrator", "nope"}},
		{"кандидатов 0", "modes:\n  balanced:\n    candidates: 0\n", []string{"modes.balanced.candidates", "0"}},
		{"потолок 3", "modes:\n  balanced:\n    max_paid_calls: 3\n", []string{"modes.balanced.max_paid_calls", "3"}},
		{"потолок 9", "modes:\n  quality:\n    max_paid_calls: 9\n", []string{"modes.quality.max_paid_calls", "9"}},
		{"зонды", "modes:\n  balanced:\n    probes: never\n", []string{"modes.balanced.probes", "never"}},
		{"потолок у cheap", "modes:\n  cheap:\n    max_paid_calls: 4\n", []string{"modes.cheap.max_paid_calls", "no such parameter"}},
		{"зонды у quality", "modes:\n  quality:\n    probes: auto\n", []string{"modes.quality.probes", "no such parameter"}},
		{"зонды у cheap", "modes:\n  cheap:\n    probes: auto\n", []string{"modes.cheap.probes"}},
		{"опечатка", "modes:\n  balanced:\n    candidate: 2\n", []string{"modes.balanced.candidate"}},
		{"незнакомый режим", "modes:\n  turbo:\n    candidates: 2\n", []string{"modes.turbo"}},
		{"эскалации не настраиваются", "modes:\n  quality:\n    escalations: 2\n", []string{"modes.quality.escalations"}},
		{"не словарь", "modes:\n  - cheap\n", []string{"modes"}},
		{"режим не словарь", "modes:\n  cheap: 2\n", []string{"modes.cheap"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := modesLoad(t, c.yaml)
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

// У cheap платный профиль ведёт только планировщик: одно семейство допустимо.
func TestModesCheapPaidSameFamily(t *testing.T) {
	if _, err := modesLoad(t, "modes:\n  cheap:\n    paid: qwen-paid\n"); err != nil {
		t.Fatal(err)
	}
	// Пустой режим и пустой раздел — не ошибка.
	if _, err := modesLoad(t, "modes:\n  balanced:\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := modesLoad(t, "modes: {}\n"); err != nil {
		t.Fatal(err)
	}
}

func TestModesInRepoConfig(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), modesProfiles)
	csbxWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "modes:\n  balanced:\n    candidates: 1\n")
	_, err := Load(global, repo)
	if err == nil || !strings.Contains(err.Error(), "modes can be set only in the shared config") {
		t.Fatalf("err = %v", err)
	}
	// Ключ режима в репозитории проверяется так же строго.
	csbxWrite(t, filepath.Join(repo, ".fibe", "profiles.yaml"), "modes:\n  turbo: {}\n")
	if _, err := Load(global, repo); err == nil {
		t.Fatal("unknown mode in the repo config accepted")
	}
}

// Прежняя версия fibe читает конфиг без строгой проверки ключей: раздел modes
// ей незнаком и пропускается (проверка — тем же разбором, что у readLayer).
func TestModesUnknownToOldVersion(t *testing.T) {
	var old struct {
		DefaultLocal string             `yaml:"default_local"`
		Profiles     map[string]Profile `yaml:"profiles"`
	}
	global := t.TempDir()
	path := filepath.Join(global, "profiles.yaml")
	csbxWrite(t, path, modesProfiles+"modes:\n  balanced:\n    candidates: 2\n")
	cfg, err := readLayer(path, nil)
	if err != nil || cfg.Modes.Balanced == nil {
		t.Fatalf("readLayer: %v %+v", err, cfg)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &old); err != nil || old.DefaultLocal != "stand" {
		t.Fatalf("old version: %v %+v", err, old)
	}
}

// default_local и default_paid важнее порядка имён.
func TestModesDefaultsFromConfig(t *testing.T) {
	cfg, err := modesLoad(t, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultLocal, cfg.DefaultPaid = "stand2", "claude-sonnet"
	if m := modeOf(t, cfg, ModeBalanced); m.Local != "stand2" || m.Paid != "claude-sonnet" {
		t.Fatalf("%+v", m)
	}
}

// Неизвестное семейство (стенд назовёт его сам) — не одно семейство с платным.
func TestModesUnknownFamily(t *testing.T) {
	global := t.TempDir()
	csbxWrite(t, filepath.Join(global, "profiles.yaml"), `profiles:
  stand:
    kind: local_stand
    base_url: http://127.0.0.1:8004
  paid:
    kind: claude_sub
    model: sonnet
modes:
  balanced:
    local: stand
    paid: paid
`)
	if _, err := Load(global, ""); err != nil {
		t.Fatal(err)
	}
}
