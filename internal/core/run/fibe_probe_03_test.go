package run

import (
	"os"
	"path/filepath"
	"testing"
)

// Зонд: успешная запись writeOrRemove полностью заменяет прежнее содержимое файла.
func TestProbeWriteOrRemoveSuccessOverwrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c1.patch")
	if err := os.WriteFile(p, []byte("СТАРОЕ-ДЛИННОЕ-СОДЕРЖИМОЕ-СТАРОЕ-ДЛИННОЕ"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeOrRemove(p, []byte("новое")); err != nil {
		t.Fatalf("writeOrRemove: %v", err)
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != "новое" {
		t.Fatalf("содержимое %q err=%v", b, err)
	}
	if err := writeOrRemove(p, nil); err != nil {
		t.Fatalf("пустая запись: %v", err)
	}
	if st, err := os.Stat(p); err != nil || st.Size() != 0 {
		t.Fatalf("пустой файл должен остаться: %v", err)
	}
}
