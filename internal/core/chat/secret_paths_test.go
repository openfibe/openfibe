package chat

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Сбор секретов для песочницы диалога: подкаталоги, найденный каталог не
// обходится, .git пропускается, корень-ссылка, предел обхода.
func TestSecretPaths(t *testing.T) {
	t.Parallel()
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".env", "sub/deep/.env", ".ssh/id_rsa", ".env.d/inner", ".git/.env", "a.txt"} {
		p := filepath.Join(real, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	walked, got, err := secretPaths(link, 100)
	if err != nil {
		t.Fatal(err)
	}
	if walked != real {
		t.Errorf("корень обхода: %s, ждали %s", walked, real)
	}
	want := []string{filepath.Join(real, ".env"), filepath.Join(real, ".env.d"), filepath.Join(real, ".ssh", "id_rsa"), filepath.Join(real, "sub", "deep", ".env")}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("секреты: %v, ждали %v", got, want)
	}
	if _, _, err := secretPaths(real, 3); err == nil || !strings.Contains(err.Error(), "more than 3") {
		t.Errorf("предел: %v", err)
	}
}
