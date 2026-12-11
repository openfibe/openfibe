package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
)

// Замороженный тест change'а secret-unicode-fold: на APFS «ſ» (U+017F) в имени —
// это «s», id_rſa открывает id_rsa.

func TestSecretNameUnicodeFold(t *testing.T) {
	for name, want := range map[string]bool{
		"id_rſa":          true,
		"ID_RſA.bak":      true,
		"id_ecdſa":        true,
		"id_rsa":          true,
		"x.Key":           true, // знак кельвина
		".ENV.local":      true,
		"rſa.go":          false,
		"id_rs.go":        false,
		"keys.go":         false,
		"environment.env": false,
	} {
		if got := isSecret(name); got != want {
			t.Errorf("isSecret(%q) = %v", name, got)
		}
	}
}

// Сценарий «Буква ſ в имени секрета».
func TestSecretUnicodeNameInTools(t *testing.T) {
	root := t.TempDir()
	put(t, root, "id_rſa", "TOKEN=jkl\n")
	put(t, root, "ID_ECDſA.pub", "TOKEN=mno\n")
	put(t, root, "a.txt", "TOKEN=public\n")
	s := newSet(t, root, executor.ModeImplement)

	for _, name := range []string{"id_rſa", "ID_ECDſA.pub"} {
		tpWantErr(t, "read_file "+name, call(t, s, "read_file", map[string]any{"path": name}), "is a secret", "TOKEN")
		tpWantErr(t, "edit_file "+name, call(t, s, "edit_file", map[string]any{
			"path": name, "old_string": "TOKEN", "new_string": "X",
		}), "is a secret")
		if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || !strings.HasPrefix(string(data), "TOKEN=") {
			t.Fatalf("%s изменён: %v, %q", name, err, data)
		}
	}
	tpWantErr(t, "cat", tpTerminal(t, s, "cat id_rſa"), "is a secret", "TOKEN")

	grep := call(t, s, "grep", map[string]any{"pattern": "TOKEN"})
	if !strings.Contains(grep.Content, "public") || strings.Contains(grep.Content, "jkl") || strings.Contains(grep.Content, "mno") {
		t.Fatalf("grep: %s", grep.Content)
	}
	glob := call(t, s, "glob", map[string]any{"pattern": "*"})
	if !strings.Contains(glob.Content, "a.txt") || strings.Contains(strings.ToLower(glob.Content), "id_") {
		t.Fatalf("glob: %s", glob.Content)
	}
}
