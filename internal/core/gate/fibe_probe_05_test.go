package gate_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/gate"
)

// Зонд: ошибка чтения замороженного файла (Stat прошёл) остаётся ошибкой сверки.
func TestProbeVerifyManifestReadErrorStaysError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root читает любой файл")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a_test.go")
	if err := os.WriteFile(p, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := gate.BuildManifest(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
	if got, err := gate.VerifyManifest(dir, m); err == nil {
		t.Fatalf("ожидали ошибку сверки, получили %v", got)
	}
}
