package config

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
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
	// Ревью этапа 5: профиль, который называет сам изменяемый слой, не удалить, даже
	// если в собранном конфиге его перекрыл репозиторий — файл остался бы с именем
	// без профиля, и сломались бы другие проекты.
	repo := t.TempDir()
	dsWrite(t, RepoPath(repo), "default_paid: claude-opus\n")
	if _, err := DeleteProfile(global, repo, false, cur.Version, "claude-sonnet"); err == nil || !strings.Contains(err.Error(), "default_paid") {
		t.Fatalf("занят своим слоем, перекрыт репозиторием: %v", err)
	}
	if got := Describe(global, repo).Uses("claude-sonnet"); strings.Join(got, ",") != "default_paid" {
		t.Errorf("занятость для экрана: %v", got)
	}
	if got := Describe(global, "").Uses("stand"); strings.Join(got, ",") != "default_local" {
		t.Errorf("ключ назван дважды: %v", got)
	}
	// Профиль из слоя репозитория: общий файл, где имя перекрыто, его не держит —
	// после удаления из репозитория останется общий профиль с тем же именем.
	dsWrite(t, RepoPath(repo), "default_paid: claude-opus\nprofiles:\n  claude-sonnet:\n    kind: claude_sub\n    family: claude\n    lane: paid\n    model: sonnet\n")
	if got := Describe(global, repo).Uses("claude-sonnet"); len(got) != 0 {
		t.Errorf("профиль репозитория: %v", got)
	}
	dsWrite(t, RepoPath(repo), "default_paid: claude-opus\n")
	f, err := Save(global, "", false, cur.Version, []Edit{{Key: []string{"default_paid"}, Value: "claude-opus"}})
	if err != nil {
		t.Fatal(err)
	}
	// Занятый в слое репозитория тоже не удалить из общего.
	dsWrite(t, RepoPath(repo), "default_paid: claude-sonnet\n")
	if _, err := DeleteProfile(global, repo, false, f.Version, "claude-sonnet"); err == nil || !strings.Contains(err.Error(), "default_paid") {
		t.Fatalf("занят репозиторием: %v", err)
	}
	if _, err := DeleteProfile(global, "", false, f.Version, "claude-sonnet"); err != nil {
		t.Fatalf("свободный: %v", err)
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

// add-gui 5.9, спека app-settings «Разрешения и рой», «Поведение, вид и данные»:
// команды без вопроса, срок снимков не меньше 30 дней, режим новых диалогов.
func TestAppSettingsFields(t *testing.T) {
	dir := t.TempDir()
	f, err := SaveApp(dir, "", []Edit{
		{Key: []string{"allowed_commands"}, Value: []string{"npm test", "make lint"}},
		{Key: []string{"snapshot_days"}, Value: 45},
		{Key: []string{"new_chat_mode"}, Value: "plan"},
		{Key: []string{"swarm_sandbox"}, Value: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := LoadApp(dir)
	if err != nil || strings.Join(s.AllowedCommands, "|") != "npm test|make lint" || s.SnapshotDays != 45 || s.NewChatMode != "plan" || !s.SwarmSandbox {
		t.Fatalf("поля: %+v %v", s, err)
	}
	if s.Retention() != 45*24*time.Hour || (AppSettings{}).Retention() != 30*24*time.Hour {
		t.Errorf("срок: %v %v", s.Retention(), (AppSettings{}).Retention())
	}
	for _, bad := range []Edit{
		{Key: []string{"snapshot_days"}, Value: 29},
		{Key: []string{"snapshot_days"}, Value: -1},
		{Key: []string{"snapshot_days"}, Value: MaxSnapshotDays + 1},
		{Key: []string{"snapshot_days"}, Value: 106752}, // time.Duration переполнилась бы
		{Key: []string{"new_chat_mode"}, Value: "quality"},
		{Key: []string{"allowed_commands"}, Value: []string{"npm test", " "}},
		{Key: []string{"unknown_key"}, Value: 1},
	} {
		if _, err := SaveApp(dir, f.Version, []Edit{bad}); err == nil {
			t.Errorf("записано %v", bad)
		}
	}
	if msg := func() string {
		_, err := SaveApp(dir, f.Version, []Edit{{Key: []string{"snapshot_days"}, Value: 29}})
		return err.Error()
	}(); !strings.Contains(msg, "at least 30") {
		t.Errorf("текст: %s", msg)
	}
	if _, err := SaveApp(dir, f.Version, []Edit{{Key: []string{"snapshot_days"}, Value: MaxSnapshotDays + 1}}); err == nil || !strings.Contains(err.Error(), "at most 36500") {
		t.Errorf("верхняя граница: %v", err)
	}
	if (AppSettings{SnapshotDays: MaxSnapshotDays}).Retention() != MaxSnapshotDays*24*time.Hour {
		t.Error("наибольший срок")
	}
}
