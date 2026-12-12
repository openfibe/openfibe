package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/files"
)

// Без настройки — системный редактор текста; с настройкой — заданная программа.
func TestEditorCommand(t *testing.T) {
	for _, c := range []struct {
		editor, goos string
		name         string
		args         []string
	}{
		{"", "darwin", "open", []string{"-t", "/p/a.go"}},
		{"", "linux", "xdg-open", []string{"/p/a.go"}},
		{"  ", "darwin", "open", []string{"-t", "/p/a.go"}},
		{"code", "darwin", "code", []string{"/p/a.go"}},
		{"/Applications/My Editor.app/bin/edit", "linux", "/Applications/My Editor.app/bin/edit", []string{"/p/a.go"}},
	} {
		name, args := EditorCommand(c.editor, c.goos, "/p/a.go")
		if name != c.name || !reflect.DeepEqual(args, c.args) {
			t.Errorf("%q/%s: %s %q, want %s %q", c.editor, c.goos, name, args, c.name, c.args)
		}
	}
}

type flsUI map[string]json.RawMessage

func (u flsUI) UI(_ context.Context, key string) (json.RawMessage, error) { return u[key], nil }
func (u flsUI) SetUI(_ context.Context, key string, v json.RawMessage) error {
	u[key] = v
	return nil
}

// Файл открывается программой из настроек; нет программы — понятная ошибка; наружу — отказ.
func TestOpenInEditor(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, "out")); err != nil {
		t.Fatal(err)
	}
	ui := flsUI{EditorKey: json.RawMessage(`"myedit"`)}
	var started []string
	a := &FilesAPI{ui: ui, goos: "linux",
		lookPath: func(name string) (string, error) {
			if name == "myedit" {
				return "/bin/myedit", nil
			}
			return "", errors.New("not found")
		},
		start: func(name string, args []string) error {
			started = append(append(started, name), args...)
			return nil
		},
	}
	ctx := context.Background()
	if err := a.OpenInEditor(ctx, root, "a.go"); err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(filepath.Join(root, "a.go"))
	if !reflect.DeepEqual(started, []string{"/bin/myedit", real}) {
		t.Fatalf("запуск: %q", started)
	}

	started = nil
	if err := a.OpenInEditor(ctx, root, "out"); !errors.Is(err, files.ErrOutside) || started != nil {
		t.Fatalf("наружу: %v, %q", err, started)
	}
	ui[EditorKey] = json.RawMessage(`"nosuch"`)
	if err := a.OpenInEditor(ctx, root, "a.go"); err == nil || !strings.Contains(err.Error(), `editor "nosuch" not found`) || started != nil {
		t.Fatalf("нет программы: %v, %q", err, started)
	}
	// Без настройки — xdg-open на Linux.
	delete(ui, EditorKey)
	if err := a.OpenInEditor(ctx, root, "a.go"); err == nil || !strings.Contains(err.Error(), `"xdg-open"`) {
		t.Fatalf("системный: %v", err)
	}
}
