package gate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Замороженный тест change'а candidate-diff-failure, круг fix1 (ревью b39f611):
// путь, до которого кандидат закрыл дорогу, — изменённый тест, а не ошибка сверки.
func TestVerifyManifestUnreachablePath(t *testing.T) {
	dir := t.TempDir()
	data := filepath.Join(dir, "testdata")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"a_test.go", "testdata/in"} {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte("package a\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := BuildManifest(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("каталог закрыт", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root входит в закрытый каталог")
		}
		if err := os.Chmod(data, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(data, 0o755) })
		if got, err := VerifyManifest(dir, m); err != nil || !slices.Equal(got, []string{"testdata/in"}) {
			t.Fatalf("сверка: %v, %v", got, err)
		}
	})
	t.Run("имя ссылки длиннее предела", func(t *testing.T) {
		path := filepath.Join(dir, "a_test.go")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(strings.Repeat("a", 300), path); err != nil {
			t.Fatal(err)
		}
		if got, err := VerifyManifest(dir, m); err != nil || !slices.Equal(got, []string{"a_test.go"}) {
			t.Fatalf("сверка: %v, %v", got, err)
		}
	})
}
