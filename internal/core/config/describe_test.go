package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// add-gui 5.8, спека app-settings «Где живут настройки», «Модели».

func dsWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// dsGlobal — общий конфиг и раздел не из sections: его ключ не раскрывается.
const dsGlobal = wrGlobal + "plain_map:\n  a: 1\n"

// Сценарий «Перекрытое значение»: действующее значение и файл, который его задаёт.
func TestDescribeSources(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	dsWrite(t, GlobalPath(global), dsGlobal)
	dsWrite(t, RepoPath(repo), "default_local: mini\ngate_cmd: make check\nprofiles:\n  mini:\n    kind: local_stand\n    family: qwen\n")
	d := Describe(global, repo)
	if d.Error != "" || d.Global.Error != "" || d.Repo.Error != "" {
		t.Fatalf("ошибки: %q %q %q", d.Error, d.Global.Error, d.Repo.Error)
	}
	if d.Effective.DefaultLocal != "mini" || d.Effective.DefaultPaid != "claude-sonnet" {
		t.Errorf("действующие: %+v", d.Effective)
	}
	for key, want := range map[string]string{
		"default_local":      RepoPath(repo),
		"default_paid":       GlobalPath(global),
		"gate_cmd":           RepoPath(repo),
		"profiles.mini":      RepoPath(repo),
		"profiles.stand":     GlobalPath(global),
		"plain_map":          GlobalPath(global),
		"modes.quality":      GlobalPath(global),
		"skills.allow_shell": GlobalPath(global),
		"custom_thing":       GlobalPath(global),
	} {
		if got := d.Source[key]; got != want {
			t.Errorf("источник %s: %q, ждали %q", key, got, want)
		}
	}
	if _, ok := d.Source["plain_map.a"]; ok {
		t.Error("раскрыт ключ не из разделов")
	}
	if _, ok := d.Source["gate_timeout_min"]; ok {
		t.Error("у незаданного ключа есть источник")
	}
	if d.Global.Values == nil || d.Global.Values.DefaultLocal != "stand" || d.Repo.Values == nil || d.Repo.Values.DefaultLocal != "mini" {
		t.Errorf("значения слоёв: %+v / %+v", d.Global.Values, d.Repo.Values)
	}
	if !slices.Contains(d.Repo.Set, "default_local") || slices.Contains(d.Global.Set, "gate_cmd") {
		t.Errorf("заданные ключи: общий %v, репозиторий %v", d.Global.Set, d.Repo.Set)
	}
	if string(d.Global.File.Data) != dsGlobal || d.Global.File.Version != versionOf([]byte(dsGlobal)) || d.Repo.File.Path != RepoPath(repo) {
		t.Errorf("файлы: %+v", d.Global.File)
	}
	if len(d.Modes) != 3 || d.Modes[0].Name != ModeCheap || d.Modes[2].Paid != "claude-opus" || d.Modes[1].Paid != "claude-sonnet" || d.Modes[2].MaxPaidCalls != 8 {
		t.Errorf("режимы: %+v", d.Modes)
	}
}

// Сценарий «Файл с ошибкой»: описание есть, ошибка называет файл и место.
func TestDescribeBrokenLayer(t *testing.T) {
	global, repo := t.TempDir(), t.TempDir()
	dsWrite(t, GlobalPath(global), wrGlobal)
	dsWrite(t, RepoPath(repo), "profiles:\n  x: [\n")
	d := Describe(global, repo)
	if d.Global.Error != "" || !strings.Contains(d.Repo.Error, RepoPath(repo)) || !strings.Contains(d.Repo.Error, "line ") {
		t.Errorf("ошибка слоя: %q", d.Repo.Error)
	}
	if d.Repo.Values != nil || d.Global.Values == nil {
		t.Errorf("значения слоёв: %+v / %+v", d.Global.Values, d.Repo.Values)
	}
	if d.Effective != nil || !strings.Contains(d.Error, RepoPath(repo)) {
		t.Errorf("собранный конфиг: %v %q", d.Effective, d.Error)
	}
	if string(d.Repo.File.Data) != "profiles:\n  x: [\n" || len(d.Global.Set) == 0 {
		t.Errorf("содержимое: %+v", d.Repo)
	}
	// Правило слоя: modes в репозитории — ошибка этого слоя.
	dsWrite(t, RepoPath(repo), "modes:\n  cheap:\n    candidates: 2\n")
	if d := Describe(global, repo); !strings.Contains(d.Repo.Error, "modes can be set only in the shared config") {
		t.Errorf("правило слоя: %q", d.Repo.Error)
	}
	// Файлов нет — пустое описание без ошибок.
	d = Describe(t.TempDir(), t.TempDir())
	if d.Error != "" || d.Global.Error != "" || d.Global.File.Version != "" || d.Effective == nil || d.Global.Values != nil || d.Repo.Values != nil {
		t.Errorf("без файлов: %+v", d)
	}
	// Без проекта слоя репозитория нет: .fibe текущего каталога не читается.
	cwd := t.TempDir()
	dsWrite(t, filepath.Join(cwd, ".fibe", "profiles.yaml"), "default_local: [\n")
	t.Chdir(cwd)
	if d := Describe(global, ""); d.Repo.File.Path != "" || d.Repo.Error != "" || d.Repo.Set != nil {
		t.Errorf("без проекта: %+v", d.Repo)
	}
}

// Сценарий «Удаление занятого профиля»: где профиль занят.
func TestUses(t *testing.T) {
	global := t.TempDir()
	dsWrite(t, GlobalPath(global), strings.Replace(wrGlobal, "  cheap:\n    candidates: 2\n", "  cheap:\n    candidates: 2\n    orchestrator: claude-opus\n", 1))
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Uses("claude-opus"); !slices.Equal(got, []string{"modes.cheap.orchestrator", "modes.quality.paid"}) {
		t.Errorf("claude-opus: %v", got)
	}
	if got := cfg.Uses("claude-sonnet"); !slices.Equal(got, []string{"default_paid"}) {
		t.Errorf("claude-sonnet: %v", got)
	}
	if got := cfg.Uses("stand"); !slices.Equal(got, []string{"default_local"}) {
		t.Errorf("stand: %v", got)
	}
	if got := cfg.Uses("nobody"); len(got) != 0 {
		t.Errorf("nobody: %v", got)
	}
}

// Судья и планировщик режимов — тоже использование профиля (codex-subscription 3.2).
func TestUsesJudgePlanner(t *testing.T) {
	global := t.TempDir()
	data := strings.Replace(wrGlobal, "  claude-opus:\n", "  gpt:\n    kind: codex_sub\n    family: gpt\n    lane: paid\n    model: gpt-5\n\n  claude-opus:\n", 1)
	data = strings.Replace(data, "  quality:\n    paid: claude-opus\n", "  quality:\n    paid: claude-opus\n    judge: gpt\n    planner: gpt\n", 1)
	dsWrite(t, GlobalPath(global), data)
	cfg, err := Load(global, "")
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Uses("gpt")
	if !slices.Contains(got, "modes.quality.judge") || !slices.Contains(got, "modes.quality.planner") {
		t.Errorf("gpt: %v", got)
	}
}
