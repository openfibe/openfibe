package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Проба: граница instructions, глубокая копия, старый конфиг.
func TestProbe11InstructionsBoundary(t *testing.T) {
	for _, c := range []struct {
		n  int
		ok bool
	}{{0, true}, {65536, true}, {65537, false}} {
		dir := t.TempDir()
		y := "instructions: " + strings.Repeat("a", c.n) + "\n"
		if c.n == 0 {
			y = "snapshot_days: 30\n"
		}
		_ = os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(y), 0o600)
		s, _, err := config.LoadApp(dir)
		if c.ok && err != nil {
			t.Fatalf("n=%d: %v", c.n, err)
		}
		if !c.ok && (err == nil || !strings.Contains(err.Error(), "instructions: ") || !strings.Contains(err.Error(), "at most 65536 bytes")) {
			t.Fatalf("n=%d: %v", c.n, err)
		}
		if c.ok && c.n > 0 && len(s.Instructions) != c.n {
			t.Fatalf("len %d", len(s.Instructions))
		}
	}
	if config.MaxInstructionsBytes != 65536 {
		t.Fatal("const")
	}
}

// Размер считается в байтах, а не в рунах.
func TestProbe11InstructionsBytesNotRunes(t *testing.T) {
	dir := t.TempDir()
	y := "instructions: " + strings.Repeat("я", 40000) + "\n" // 80000 байт
	_ = os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(y), 0o600)
	if _, _, err := config.LoadApp(dir); err == nil || !strings.Contains(err.Error(), "at most 65536 bytes") {
		t.Fatalf("%v", err)
	}
}

func TestProbe11OldConfig(t *testing.T) {
	dir := t.TempDir()
	s, _, err := config.LoadApp(dir) // файла нет
	if err != nil || s.Instructions != "" || s.StageProfiles != nil {
		t.Fatalf("%+v %v", s, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "app.yaml"), []byte("snapshot_days: 31\n"), 0o600)
	s, _, err = config.LoadApp(dir)
	if err != nil || s.Instructions != "" || s.StageProfiles != nil {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestProbe11StageProfileCopy(t *testing.T) {
	dir := t.TempDir()
	y := "stage_profiles:\n  mr:\n    require_full_rules: true\n    stages:\n      - {id: t, command: [go, test]}\n      - {id: r, review: {reviewers: [a, b]}}\n"
	_ = os.WriteFile(filepath.Join(dir, "app.yaml"), []byte(y), 0o600)
	s, _, err := config.LoadApp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.StageProfile("nope"); ok {
		t.Fatal("unknown profile found")
	}
	want, _ := s.StageProfile("mr")
	p, ok := s.StageProfile("mr")
	if !ok || !p.RequireFullRules || len(p.Stages) != 2 {
		t.Fatalf("%+v", p)
	}
	p.Stages[0].Command[0] = "rm"
	p.Stages[0].ID = "zzz"
	p.Stages[1].Review.Reviewers[0] = "evil"
	p.Stages[1].Review.Reviewers = append(p.Stages[1].Review.Reviewers, "x")
	p.Stages = append(p.Stages[:1], config.Stage{ID: "q"})
	p.RequireFullRules = false
	got, _ := s.StageProfile("mr")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("настройки изменились: %+v", got)
	}
	if got.Stages[0].Command[0] != "go" || got.Stages[1].Review.Reviewers[0] != "a" {
		t.Fatal("общие срезы")
	}
}
