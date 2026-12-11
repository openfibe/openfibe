package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func TestProbeReadFileEdges(t *testing.T) {
	root := t.TempDir()
	s, err := tools.New(tools.Options{Root: root, Mode: executor.ModeImplement})
	if err != nil {
		t.Fatal(err)
	}
	call := func(name string, in map[string]any) tools.Result {
		b, _ := json.Marshal(in)
		return s.Exec(context.Background(), name, b)
	}
	if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("l1\nl2\nl3\nl4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "id_rsa_x"), []byte("k"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := call("read_file", map[string]any{"path": "f.txt"})
	if r.IsError || r.Content != "l1\nl2\nl3\nl4\n" {
		t.Errorf("полное чтение без номеров строк: %+v", r)
	}
	r = call("read_file", map[string]any{"path": "f.txt", "offset": 100})
	if r.IsError || strings.TrimSpace(r.Content) != "" {
		t.Errorf("offset за концом: %+v", r)
	}
	r = call("read_file", map[string]any{"path": "f.txt", "limit": 0})
	if r.IsError || !strings.Contains(r.Content, "l4") {
		t.Errorf("limit 0 — до конца: %+v", r)
	}
	for _, p := range []string{".", "missing.txt", "../outside.txt"} {
		if r := call("read_file", map[string]any{"path": p}); !r.IsError {
			t.Errorf("%q должен быть ошибкой", p)
		}
	}
	r = call("read_file", map[string]any{"path": "id_rsa_x"})
	if !r.IsError || !strings.Contains(r.Content, "is a secret") {
		t.Errorf("секрет: %+v", r)
	}
	r = call("write_file", map[string]any{"path": "x/y/z.txt", "content": "héllo"})
	if r.IsError || !strings.Contains(r.Content, "x/y/z.txt") || !strings.Contains(r.Content, "6") {
		t.Errorf("write_file отчёт (путь и байты): %+v", r)
	}
}
