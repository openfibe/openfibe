package gate

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// Замороженный тест change'а candidate-diff-failure: замороженный путь, который
// перестал быть обычным файлом, — изменённый тест, а не ошибка сверки.
func TestVerifyManifestFrozenPathKind(t *testing.T) {
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name  string
		spoil func(t *testing.T, dir string) error
		want  []string
	}{
		{"каталог", func(t *testing.T, dir string) error {
			remove(t, filepath.Join(dir, "a_test.go"))
			return os.Mkdir(filepath.Join(dir, "a_test.go"), 0o755)
		}, []string{"a_test.go"}},
		{"файл на месте testdata", func(t *testing.T, dir string) error {
			remove(t, filepath.Join(dir, "testdata"))
			return os.WriteFile(filepath.Join(dir, "testdata"), nil, 0o644)
		}, []string{"testdata/in"}},
		{"циклическая ссылка", func(t *testing.T, dir string) error {
			remove(t, filepath.Join(dir, "a_test.go"))
			return os.Symlink("a_test.go", filepath.Join(dir, "a_test.go"))
		}, []string{"a_test.go"}},
		{"FIFO", func(t *testing.T, dir string) error {
			remove(t, filepath.Join(dir, "a_test.go"))
			return syscall.Mkfifo(filepath.Join(dir, "a_test.go"), 0o644)
		}, []string{"a_test.go"}},
		{"ссылка на файл с тем же содержимым", func(t *testing.T, dir string) error {
			if err := os.Rename(filepath.Join(dir, "a_test.go"), filepath.Join(dir, "a.txt")); err != nil {
				return err
			}
			return os.Symlink("a.txt", filepath.Join(dir, "a_test.go"))
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "testdata"), 0o755); err != nil {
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
			if err := tc.spoil(t, dir); err != nil {
				t.Fatal(err)
			}
			type answer struct {
				tampered []string
				err      error
			}
			done := make(chan answer, 1)
			go func() {
				got, err := VerifyManifest(dir, m)
				done <- answer{got, err}
			}()
			select {
			case a := <-done:
				if a.err != nil || !slices.Equal(a.tampered, tc.want) {
					t.Fatalf("сверка: %v, %v; ожидали %v", a.tampered, a.err, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("сверка ждёт чтения не обычного файла")
			}
		})
	}
}

// Нечитаемый файл остаётся ошибкой сверки: это может быть сбой машины.
func TestVerifyManifestUnreadableIsError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает файл без прав")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "a_test.go")
	if err := os.WriteFile(path, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := BuildManifest(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if got, err := VerifyManifest(dir, m); err == nil {
		t.Fatalf("ожидали ошибку сверки, получили %v", got)
	}
}
