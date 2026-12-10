package gate_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gate"
)

// Зонд: вид замороженного пути — граничные случаи os.Stat.
func TestProbeVerifyManifestPathKinds(t *testing.T) {
	setup := func(t *testing.T) (string, *gate.Manifest) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a_test.go"), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		m, err := gate.BuildManifest(dir, nil)
		if err != nil {
			t.Fatal(err)
		}
		return dir, m
	}
	p := func(dir string) string { return filepath.Join(dir, "a_test.go") }

	t.Run("ссылка на каталог", func(t *testing.T) {
		dir, m := setup(t)
		os.Remove(p(dir))
		if err := os.Mkdir(filepath.Join(dir, "d"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("d", p(dir)); err != nil {
			t.Fatal(err)
		}
		got, err := gate.VerifyManifest(dir, m)
		if err != nil || !slices.Equal(got, []string{"a_test.go"}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("висячая ссылка", func(t *testing.T) {
		dir, m := setup(t)
		os.Remove(p(dir))
		if err := os.Symlink("nowhere", p(dir)); err != nil {
			t.Fatal(err)
		}
		got, err := gate.VerifyManifest(dir, m)
		if err != nil || !slices.Equal(got, []string{"a_test.go"}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("ссылка на файл с другим содержимым", func(t *testing.T) {
		dir, m := setup(t)
		os.Remove(p(dir))
		if err := os.WriteFile(filepath.Join(dir, "other"), []byte("package b\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("other", p(dir)); err != nil {
			t.Fatal(err)
		}
		got, err := gate.VerifyManifest(dir, m)
		if err != nil || !slices.Equal(got, []string{"a_test.go"}) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("файл без прав — ошибка сверки", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root")
		}
		dir, m := setup(t)
		if err := os.Chmod(p(dir), 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(p(dir), 0o644)
		got, err := gate.VerifyManifest(dir, m)
		if err == nil {
			t.Fatalf("ожидали ошибку сверки, получили %v", got)
		}
	})
	t.Run("нетронутый файл", func(t *testing.T) {
		dir, m := setup(t)
		got, err := gate.VerifyManifest(dir, m)
		if err != nil || len(got) != 0 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}
