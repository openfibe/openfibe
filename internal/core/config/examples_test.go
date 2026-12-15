package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Примеры из examples/ обязаны загружаться действующим загрузчиком конфига
// и задавать ровно того исполнителя, который обещает имя файла: yaml.v3
// разбирает нестрого, опечатка в ключе `executor` иначе осталась бы незамеченной.
func TestExamplesLoad(t *testing.T) {
	cases := []struct {
		file     string
		executor string // исполнитель локального профиля
	}{
		{"profiles.cli.yaml", "cli"},
		{"profiles.native.yaml", "native"},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", tc.file))
			if err != nil {
				t.Fatalf("чтение примера: %v", err)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(dir, "")
			if err != nil {
				t.Fatalf("пример %s не загрузился: %v", tc.file, err)
			}
			local, ok := cfg.Profiles[cfg.DefaultLocal]
			if !ok {
				t.Fatalf("default_local %q не найден среди профилей", cfg.DefaultLocal)
			}
			if local.Kind != KindLocalStand {
				t.Errorf("локальный профиль: kind = %q, нужен %q", local.Kind, KindLocalStand)
			}
			if local.Executor != tc.executor {
				t.Errorf("локальный профиль: executor = %q, нужен %q", local.Executor, tc.executor)
			}
			if local.BaseURL == "" || len(local.Models) == 0 {
				t.Errorf("локальный профиль: нужны base_url и models")
			}
			paid, ok := cfg.Profiles[cfg.DefaultPaid]
			if !ok {
				t.Fatalf("default_paid %q не найден среди профилей", cfg.DefaultPaid)
			}
			if paid.Kind != KindClaudeSub || paid.Lane != "paid" {
				t.Errorf("платный профиль: kind = %q, lane = %q", paid.Kind, paid.Lane)
			}
		})
	}
}

// Закомментированный раздел modes примеров, раскрытый, загружается и даёт
// прежние числа: пример не расходится с загрузчиком (add-gui 3.0).
func TestExamplesModesBlock(t *testing.T) {
	for _, file := range []string{"profiles.cli.yaml", "profiles.native.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", file))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		in := false
		for _, line := range strings.Split(string(data), "\n") {
			if line == "# modes:" {
				in = true
			}
			if in && !strings.HasPrefix(line, "#") {
				in = false
			}
			if in {
				line = strings.TrimPrefix(line, "# ")
			}
			out = append(out, line)
		}
		text := strings.Join(out, "\n")
		if !strings.Contains(text, "\nmodes:\n") {
			t.Fatalf("%s: нет раздела modes", file)
		}
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir, "")
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for name, want := range map[string][2]int{ModeCheap: {2, 1}, ModeBalanced: {3, 5}, ModeQuality: {3, 8}} {
			if m, err := cfg.Mode(name); err != nil || m.Candidates != want[0] || m.MaxPaidCalls != want[1] {
				t.Errorf("%s %s: %+v %v", file, name, m, err)
			}
		}
	}
}

// Закомментированный ключ toolchain примеров, раскрытый, проходит проверку
// загрузчика (swarm-any-language 6.2).
func TestExamplesToolchainBlock(t *testing.T) {
	for _, file := range []string{"profiles.cli.yaml", "profiles.native.yaml"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", file))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		in := false
		for _, line := range strings.Split(string(data), "\n") {
			if line == "# toolchain:" {
				in = true
			}
			if in && !strings.HasPrefix(line, "#") {
				in = false
			}
			if in {
				line = strings.TrimPrefix(line, "# ")
			}
			out = append(out, line)
		}
		text := strings.Join(out, "\n")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir, "")
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		tc := cfg.Toolchain
		if tc == nil || tc.Name != "node" || tc.Check != "npm test" || len(tc.Deps) != 1 || len(tc.Commands) != 3 || tc.TestHint == "" {
			t.Errorf("%s: toolchain = %+v", file, tc)
		}
	}
}
