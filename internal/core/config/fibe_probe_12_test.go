package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

const probe12Msg = "can be set only in the app settings (~/.config/fibe/app.yaml)"

// Проба: profiles.yaml отказывает ключам, SaveApp держит их.
func TestProbe12ProfilesRefuseKeys(t *testing.T) {
	for _, key := range []string{"instructions", "stage_profiles"} {
		for _, where := range []string{"global", "repo"} {
			global, repo := t.TempDir(), t.TempDir()
			body := key + ": x\n"
			if key == "stage_profiles" {
				body = key + ":\n  mr:\n    stages:\n      - {id: a, command: [x]}\n"
			}
			path := config.GlobalPath(global)
			if where == "repo" {
				path = config.RepoPath(repo)
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
			}
			_ = os.WriteFile(path, []byte(body), 0o600)
			_, err := config.Load(global, repo)
			if err == nil || !strings.Contains(err.Error(), key+" "+probe12Msg) {
				t.Fatalf("%s/%s: %v", where, key, err)
			}
		}
	}
	// Оба ключа сразу: первым называется instructions.
	global := t.TempDir()
	_ = os.WriteFile(config.GlobalPath(global), []byte("stage_profiles: {}\ninstructions: x\n"), 0o600)
	if _, err := config.Load(global, ""); err == nil || !strings.Contains(err.Error(), "instructions "+probe12Msg) {
		t.Fatalf("%v", err)
	}
	// Подстрока в значении или во вложенном ключе — не отказ.
	_ = os.WriteFile(config.GlobalPath(global), []byte("default_local: x\n"), 0o600)
	if _, err := config.Load(global, ""); err != nil && strings.Contains(err.Error(), probe12Msg) {
		t.Fatalf("ложный отказ: %v", err)
	}
}

func TestProbe12SaveApp(t *testing.T) {
	dir := t.TempDir()
	y := "snapshot_days: 30\nstage_profiles:\n  mr:\n    stages:\n      - {id: a, command: [go, vet]}\n"
	_ = os.WriteFile(config.AppPath(dir), []byte(y), 0o600)
	s0, f, err := config.LoadApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	f, err = config.SaveApp(dir, f.Version, []config.Edit{{Key: []string{"snapshot_days"}, Value: 45}})
	if err != nil {
		t.Fatal(err)
	}
	s, f, err := config.LoadApp(dir)
	if err != nil || s.SnapshotDays != 45 {
		t.Fatalf("%+v %v", s, err)
	}
	p0, _ := s0.StageProfile("mr")
	p, ok := s.StageProfile("mr")
	if !ok || len(p.Stages) != 1 || p.Stages[0].Command[1] != "vet" || p0.Stages[0].ID != p.Stages[0].ID {
		t.Fatalf("%+v", p)
	}
	// Создание instructions.
	if _, err = config.SaveApp(dir, f.Version, []config.Edit{{Key: []string{"instructions"}, Value: "Be brief.\n"}}); err != nil {
		t.Fatal(err)
	}
	s, f, err = config.LoadApp(dir)
	if err != nil || s.Instructions != "Be brief.\n" {
		t.Fatalf("%q %v", s.Instructions, err)
	}
	// Слишком длинный текст отказан, файл не тронут.
	before, _ := os.ReadFile(config.AppPath(dir))
	_, err = config.SaveApp(dir, f.Version, []config.Edit{{Key: []string{"instructions"}, Value: strings.Repeat("a", 65537)}})
	if err == nil || !strings.Contains(err.Error(), "at most 65536 bytes") {
		t.Fatalf("%v", err)
	}
	// Этап с command и review отказан.
	bad := map[string]any{"stages": []any{map[string]any{
		"id": "a", "command": []string{"x"}, "review": map[string]any{"reviewers": []string{"p", "q"}},
	}}}
	_, err = config.SaveApp(dir, f.Version, []config.Edit{{Key: []string{"stage_profiles", "bad"}, Value: bad}})
	if err == nil || !strings.Contains(err.Error(), "stage_profiles.bad.a: set exactly one of command or review") {
		t.Fatalf("%v", err)
	}
	after, _ := os.ReadFile(config.AppPath(dir))
	if string(before) != string(after) {
		t.Fatalf("файл изменён:\n%s", after)
	}
}
