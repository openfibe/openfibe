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

func TestProbeEditFuzzyAndEdges(t *testing.T) {
	root := t.TempDir()
	s, err := tools.New(tools.Options{Root: root, Mode: executor.ModeImplement})
	if err != nil {
		t.Fatal(err)
	}
	call := func(in map[string]any) tools.Result {
		b, _ := json.Marshal(in)
		return s.Exec(context.Background(), "edit_file", b)
	}
	put := func(name, c string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(c), mode); err != nil {
			t.Fatal(err)
		}
	}
	put("a.txt", "func f() {\n\tx := 1\n\ty := 2\n}\n", 0o755)
	if err := os.Chmod(filepath.Join(root, "a.txt"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := call(map[string]any{"path": "a.txt", "old_string": "x := 1\n  y := 2", "new_string": "z := 3"})
	if r.IsError {
		t.Fatalf("нечёткая замена: %s", r.Content)
	}
	b, _ := os.ReadFile(filepath.Join(root, "a.txt"))
	if string(b) != "func f() {\nz := 3\n}\n" {
		t.Fatalf("содержимое: %q", b)
	}
	st, _ := os.Stat(filepath.Join(root, "a.txt"))
	if st.Mode().Perm() != 0o755 {
		t.Errorf("права не сохранены: %v", st.Mode())
	}
	if r := call(map[string]any{"path": "a.txt", "old_string": "", "new_string": "q"}); !r.IsError {
		t.Errorf("пустой old_string должен быть ошибкой")
	}
	r = call(map[string]any{"path": "a.txt", "old_string": "нет такого", "new_string": "q"})
	if !r.IsError || !strings.Contains(r.Content, "не найден") {
		t.Errorf("ожидали «не найден»: %+v", r)
	}
	put("b.txt", "  a\nb\n a\nc\n", 0o644)
	r = call(map[string]any{"path": "b.txt", "old_string": "a", "new_string": "Z"})
	if !r.IsError || !strings.Contains(r.Content, "неоднозначн") {
		t.Errorf("ожидали «неоднозначн»: %+v", r)
	}
	r = call(map[string]any{"path": "b.txt", "old_string": "a", "new_string": "Z", "replace_all": true})
	if r.IsError {
		t.Fatal(r.Content)
	}
	b, _ = os.ReadFile(filepath.Join(root, "b.txt"))
	if strings.Contains(string(b), "a") {
		t.Errorf("replace_all: %q", b)
	}
}
