package tools_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/native/tools"
)

func TestProbe05NewEnglishErrors(t *testing.T) {
	_, err := tools.New(tools.Options{})
	if err == nil || err.Error() != "tools: working copy root is not set" {
		t.Fatalf("empty: %v", err)
	}
	dir := t.TempDir()
	missing := filepath.Join(dir, "nope")
	_, err = tools.New(tools.Options{Root: missing})
	if err == nil || !strings.HasPrefix(err.Error(), `tools: root "`+missing+`": `) {
		t.Fatalf("missing: %v", err)
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = tools.New(tools.Options{Root: file})
	if err == nil || err.Error() != `tools: root "`+file+`" is not a directory` {
		t.Fatalf("file: %v", err)
	}
}
