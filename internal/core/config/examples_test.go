package config

import (
	"os"
	"path/filepath"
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
		{"profiles.cli.yaml", ""},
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
