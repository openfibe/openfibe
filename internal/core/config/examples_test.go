package config

import (
	"os"
	"path/filepath"
	"testing"
)

// Примеры из examples/ обязаны загружаться действующим загрузчиком конфига.
func TestExamplesLoad(t *testing.T) {
	for _, name := range []string{"profiles.cli.yaml", "profiles.native.yaml"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "..", "examples", name))
			if err != nil {
				t.Fatalf("чтение примера: %v", err)
			}
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "profiles.yaml"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(dir, "")
			if err != nil {
				t.Fatalf("пример %s не загрузился: %v", name, err)
			}
			if _, ok := cfg.Profiles[cfg.DefaultLocal]; !ok {
				t.Fatalf("пример %s: default_local %q не найден среди профилей", name, cfg.DefaultLocal)
			}
			if _, ok := cfg.Profiles[cfg.DefaultPaid]; !ok {
				t.Fatalf("пример %s: default_paid %q не найден среди профилей", name, cfg.DefaultPaid)
			}
		})
	}
}
