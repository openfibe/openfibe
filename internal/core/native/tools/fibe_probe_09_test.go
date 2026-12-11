package tools_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func p09Exec(s *tools.Set, name string, in any) tools.Result {
	b, _ := json.Marshal(in)
	return s.Exec(context.Background(), name, b)
}

// Зонд: успешные и пустые результаты — английские.
func TestProbe09OkTexts(t *testing.T) {
	s, _ := tools.New(tools.Options{Root: t.TempDir(), Mode: executor.ModeImplement})
	if r := p09Exec(s, "write_file", map[string]any{"path": "d/a.txt", "content": "hello\n"}); r.IsError || r.Content != "wrote 6 bytes to d/a.txt" {
		t.Errorf("write: %+v", r)
	}
	if r := p09Exec(s, "edit_file", map[string]any{"path": "d/a.txt", "old_string": "hello", "new_string": "bye"}); r.IsError || r.Content != "edit applied: d/a.txt" {
		t.Errorf("edit: %+v", r)
	}
	if r := p09Exec(s, "grep", map[string]any{"pattern": "zzz"}); r.Content != "no matches" {
		t.Errorf("grep: %+v", r)
	}
	if r := p09Exec(s, "glob", map[string]any{"pattern": "**/*.zz"}); r.Content != "no files" {
		t.Errorf("glob: %+v", r)
	}
}
