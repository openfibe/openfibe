package gitx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Замороженные тесты change'а no-writes-outside, требование «Запись в рабочую
// копию не выходит за неё». Ссылка внутрь копии — TestNamedFileThroughSymlink.

// nwoRepo — в коммите link ведёт на target, а в рабочем дереве на её месте уже
// обычный путь: файл теста пользователь пишет у себя, а не сквозь ссылку.
func nwoRepo(t *testing.T, link, target, name string) string {
	t.Helper()
	ocUserConfig(t, "")
	dir := ocRepo(t, map[string]string{"x.go": "package x\n"})
	full := filepath.Join(dir, link)
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
	ocGit(t, dir, "add", "-A")
	ocGit(t, dir, "commit", "-qm", "ln")
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Сценарий «На месте файла ссылка наружу».
func TestWriteRefusesLinkedFileOutside(t *testing.T) {
	efEach(t, func(t *testing.T, commit func(dir, name, body string) (string, string, error)) {
		victim := filepath.Join(t.TempDir(), "victim")
		ocWrite(t, victim, "чужое\n", 0o644)
		dir := nwoRepo(t, "x_test.go", victim, "x_test.go")
		_, _, err := commit(dir, "x_test.go", "тест\n")
		if err == nil || !strings.Contains(err.Error(), "x_test.go") {
			t.Errorf("ожидали ошибку с именем файла, получили %v", err)
		}
		if got, rErr := os.ReadFile(victim); rErr != nil || string(got) != "чужое\n" {
			t.Errorf("чужой файл изменён: %q, %v", got, rErr)
		}
	})
}

// Тот же сценарий, ссылка относительная: из .fibe/wt/<копия> она ведёт в .fibe
// пользователя, из снимка — в каталог рядом с ним.
func TestWriteRefusesRelativeLinkOutside(t *testing.T) {
	for kind, commit := range efCommit {
		t.Run(kind, func(t *testing.T) {
			dir := nwoRepo(t, "x_test.go", "../../victim", "x_test.go")
			victim := filepath.Join(dir, ".fibe", "victim")
			if err := os.MkdirAll(filepath.Dir(victim), 0o755); err != nil {
				t.Fatal(err)
			}
			ocWrite(t, victim, "чужое\n", 0o644)
			if _, _, err := commit(dir, "x_test.go", "тест\n"); err == nil {
				t.Error("ожидали ошибку")
			}
			if got, rErr := os.ReadFile(victim); rErr != nil || string(got) != "чужое\n" {
				t.Errorf("чужой файл изменён: %q, %v", got, rErr)
			}
		})
	}
}

// Сценарий «Каталог файла — ссылка наружу».
func TestWriteRefusesLinkedDirOutside(t *testing.T) {
	efEach(t, func(t *testing.T, commit func(dir, name, body string) (string, string, error)) {
		outside := t.TempDir()
		dir := nwoRepo(t, "linked", outside, "linked/deep/x_test.go")
		_, _, err := commit(dir, "linked/deep/x_test.go", "тест\n")
		if err == nil || !strings.Contains(err.Error(), "x_test.go") {
			t.Errorf("ожидали ошибку с именем файла, получили %v", err)
		}
		entries, rErr := os.ReadDir(outside)
		if rErr != nil || len(entries) != 0 {
			t.Errorf("в чужом каталоге появилось %v, %v", entries, rErr)
		}
	})
}
