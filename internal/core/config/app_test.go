package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// Сценарий «Удаление занятого профиля»: отказ называет, где профиль занят, файл не тронут.
func TestDeleteProfile(t *testing.T) {
	global, path := wrSetup(t, wrGlobal)
	cur, _ := ReadFile(path)
	_, err := DeleteProfile(global, "", false, cur.Version, "claude-opus")
	if err == nil || !strings.Contains(err.Error(), "modes.quality.paid") {
		t.Fatalf("занятый профиль: %v", err)
	}
	_, err = DeleteProfile(global, "", false, cur.Version, "stand")
	if err == nil || !strings.Contains(err.Error(), "default_local") {
		t.Fatalf("профиль по умолчанию: %v", err)
	}
	if got := wrRead(t, path); got != wrGlobal {
		t.Fatalf("файл изменён:\n%s", got)
	}
	// Занятый в слое репозитория тоже не удалить из общего.
	repo := t.TempDir()
	dsWrite(t, RepoPath(repo), "default_paid: claude-opus\n")
	if _, err := DeleteProfile(global, repo, false, cur.Version, "claude-sonnet"); err != nil {
		t.Fatalf("свободный в собранном конфиге: %v", err)
	}
	if strings.Contains(wrRead(t, path), "claude-sonnet:") {
		t.Error("профиль не удалён")
	}
	cur, _ = ReadFile(path)
	if _, err := DeleteProfile(global, "", false, cur.Version, "nobody"); err == nil {
		t.Error("удалён несуществующий профиль")
	}
	// Профиль слоя репозитория удаляется из его файла, общий не трогается.
	dsWrite(t, RepoPath(repo), "# проект\n\nprofiles:\n  mini:\n    kind: local_stand\n    family: qwen\n")
	rf, _ := ReadFile(RepoPath(repo))
	before := wrRead(t, path)
	if _, err := DeleteProfile(global, repo, true, rf.Version, "mini"); err != nil {
		t.Fatalf("профиль репозитория: %v", err)
	}
	if got := wrRead(t, RepoPath(repo)); got != "# проект\n" || wrRead(t, path) != before {
		t.Errorf("после удаления из репозитория: %q", got)
	}
}

// Настройки приложения — отдельный файл рядом с общим конфигом.
func TestAppSettings(t *testing.T) {
	dir := t.TempDir()
	s, f, err := LoadApp(dir)
	if err != nil || s.Orchestrator != "" || f.Version != "" || f.Path != AppPath(dir) {
		t.Fatalf("пусто: %+v %+v %v", s, f, err)
	}
	f, err = SaveApp(dir, "", []Edit{{Key: []string{"orchestrator"}, Value: "stand"}})
	if err != nil {
		t.Fatal(err)
	}
	if s, _, err = LoadApp(dir); err != nil || s.Orchestrator != "stand" {
		t.Fatalf("после записи: %+v %v", s, err)
	}
	if _, err := SaveApp(dir, "stale", []Edit{{Key: []string{"orchestrator"}, Value: "x"}}); !errors.Is(err, ErrChanged) {
		t.Errorf("чужая версия: %v", err)
	}
	if _, err := SaveApp(dir, f.Version, []Edit{{Key: []string{"orchestrator"}, Value: []string{"a"}}}); err == nil {
		t.Error("записан список вместо имени")
	}
	if err := os.WriteFile(AppPath(dir), []byte("orchestrator: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadApp(dir); err == nil || !strings.Contains(err.Error(), AppPath(dir)) {
		t.Errorf("сломанный файл: %v", err)
	}
	// Конфиг fibe app.yaml не читает и не мешает.
	if _, err := Load(dir, ""); err != nil {
		t.Errorf("Load: %v", err)
	}
}
