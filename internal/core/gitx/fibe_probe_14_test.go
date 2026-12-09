package gitx_test

import (
	"os"
	"path/filepath"
	"testing"
)

// Подменённый кандидатом .git (свой репозиторий вместо файла-ссылки) не уводит git
// ни в репозиторий пользователя, ни в подмену: служебный каталог запомнен.
func TestProbeForgedGitDirIgnored(t *testing.T) {
	root, ws := wbSetup(t, false)
	wbWrite(t, filepath.Join(ws.Path, "a.txt"), "a\nправка кандидата\n")
	wbDropGit(t, ws)
	xfGit(t, ws.Path, "init", "-q")
	wbWantOwnDiff(t, ws)
	if _, err := os.Stat(filepath.Join(ws.Path, ".git", "index")); err == nil {
		t.Fatalf("подменённый репозиторий получил индекс")
	}
	wbUserUntouched(t, root)
}
