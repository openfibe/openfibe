package chat_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
)

// add-gui 5.8–5.9, спека app-settings: настройки приложения (app.yaml), которые
// читает сервис диалогов.

func appSettings(s *config.AppSettings) func(*chat.Options) {
	return func(o *chat.Options) { o.App = func() (config.AppSettings, error) { return *s, nil } }
}

// brokenApp — app.yaml не читается.
func brokenApp(o *chat.Options) {
	o.App = func() (config.AppSettings, error) {
		// Вместе с ошибкой — не пустые настройки: сервис не должен их брать.
		return config.AppSettings{NewChatMode: "plan", SnapshotDays: 30}, errors.New("load app settings app.yaml: field x not found")
	}
}

// Спека app-settings «Где живут настройки»: модель оркестратора новых диалогов —
// из настроек приложения; оркестратор режима важнее, неизвестный профиль не берётся.
func TestNewChatOrchestratorSetting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &config.AppSettings{Orchestrator: "other"}
	e := chtNew(t, chtNewStand(t, chtSteps()), appSettings(s))
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Model != "other" {
		t.Fatalf("из настроек: %+v %v", x, err)
	}
	s.Orchestrator = "gone"
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Model != "local" {
		t.Fatalf("неизвестный профиль: %+v %v", x, err)
	}
	s.Orchestrator = "other"
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		cfg.Modes = config.Modes{Balanced: &config.ModeSettings{Orchestrator: "local"}}
		return cfg, err
	}
	e.restart()
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Model != "local" {
		t.Fatalf("оркестратор режима: %+v %v", x, err)
	}
}

// Спека app-settings «Поведение, вид и данные»: режим новых диалогов.
func TestNewChatModeSetting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &config.AppSettings{}
	e := chtNew(t, chtNewStand(t, chtSteps()), appSettings(s))
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Mode != chat.ModeBuild {
		t.Fatalf("по умолчанию: %+v %v", x, err)
	}
	s.NewChatMode = chat.ModePlan
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Mode != chat.ModePlan {
		t.Fatalf("plan: %+v %v", x, err)
	}
}

func TestBuildOnlyRestoresPlanChats(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	settings := &config.AppSettings{NewChatMode: chat.ModePlan}
	e := chtNew(t, chtNewStand(t, chtSteps()), appSettings(settings))
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermDeny))
	e.must(e.svc.SetDraft(ctx, id, "draft"))
	before, err := e.store.Session(ctx, id)
	e.must(err)
	if before.Mode != chat.ModePlan {
		t.Fatal("ожидался сохранённый диалог Plan")
	}
	e.options = func(o *chat.Options) {
		appSettings(settings)(o)
		o.BuildOnly = true
	}
	e.restart()
	after, err := e.store.Session(ctx, id)
	e.must(err)
	if after.Mode != chat.ModeBuild || after.Permissions != chat.PermDeny || after.Draft != "draft" || !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Fatalf("диалог после перезапуска: %+v", after)
	}
	if err := e.svc.SetMode(ctx, id, chat.ModePlan); err == nil {
		t.Fatal("принята смена режима на Plan")
	}
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Mode != chat.ModeBuild {
		t.Fatalf("новый диалог: %+v %v", x, err)
	}
}

// Сценарий «Разрешённая команда»: команда из списка выполняется без вопроса,
// похожая — спрашивает.
func TestChatAllowedCommands(t *testing.T) {
	t.Parallel()
	s := &config.AppSettings{AllowedCommands: []string{"echo one >> log"}}
	st := chtNewStand(t, chtSteps(
		chtCalls(chtTerminal("t1", "echo one >> log")),
		chtCalls(chtTerminal("t2", "echo one >> log; echo two >> log")),
	))
	e := chtNew(t, st, appSettings(s))
	id := e.create()
	e.send(id, "работай")
	if c := chtCommandCard(t, e.card(id, 1)); c.ToolUseID != "t2" {
		t.Fatalf("карточка: %+v", c)
	}
	if got := e.read("log"); got != "one\n" {
		t.Errorf("исполнено без вопроса: %q", got)
	}
	e.must(e.svc.Stop(context.Background(), id))
}

// Срок хранения снимков из настроек: дольше 30 дней — снимки 40-дневного диалога
// остаются, 61-дневного уходят.
func TestSnapshotRetentionSetting(t *testing.T) {
	t.Parallel()
	e, _ := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("старый"),
		chtCalls(chtCall("w2", "write_file", `{"path":"b.go","content":"b1"}`)), chtText("средний"),
	)
	s := &config.AppSettings{SnapshotDays: 60}
	e.options = appSettings(s)
	day := 24 * time.Hour
	e.clock = func() time.Time { return time.Now().Add(-61 * day) }
	e.restart()
	old := e.create()
	rvtTurn(e, old, 1, "давно", 0)
	e.clock = func() time.Time { return time.Now().Add(-40 * day) }
	e.restart()
	mid := e.create()
	rvtTurn(e, mid, 1, "40 дней", 0)
	e.clock = nil
	e.restart()
	e.must(e.svc.Cleanup(context.Background()))
	if refs := rtnRefs(e); rtnHasPrefix(refs, old) || !rtnHasPrefix(refs, mid) {
		t.Errorf("ссылки: %v", refs)
	}
	if pre, err := e.svc.PreviewRevert(context.Background(), old, rvtUser(e, old, 0)); err != nil || !strings.Contains(pre.Unavailable, "after 60 days") {
		t.Errorf("превью старого: %+v %v", pre, err)
	}
}

// Ревью этапа 5: битый app.yaml не сокращает срок до 30 дней — уборка ничего не
// убирает и называет причину; прочее идёт по умолчаниям.
func TestCleanupBrokenAppSettings(t *testing.T) {
	t.Parallel()
	e, _ := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("старый"),
	)
	e.clock = func() time.Time { return time.Now().Add(-400 * 24 * time.Hour) }
	e.restart()
	old := e.create()
	rvtTurn(e, old, 1, "давно", 0)
	e.clock = nil
	e.options = brokenApp
	e.restart()
	if err := e.svc.Cleanup(context.Background()); err == nil || !strings.Contains(err.Error(), "app.yaml") {
		t.Errorf("уборка: %v", err)
	}
	if refs := rtnRefs(e); !rtnHasPrefix(refs, old) {
		t.Errorf("снимки убраны: %v", refs)
	}
	if x, err := e.svc.Create(context.Background(), e.root); err != nil || x.Mode != chat.ModeBuild {
		t.Errorf("новый диалог: %+v %v", x, err)
	}
}

// Сценарий «Удаление данных проекта»: диалоги и снимки проекта исчезают,
// файлы, .fibe/runs и диалоги другого проекта остаются.
func TestDeleteProjectData(t *testing.T) {
	t.Parallel()
	e, a := rvtEnv(t,
		chtCalls(chtCall("w1", "write_file", `{"path":"a.go","content":"a1"}`)), chtText("1"),
		chtCalls(chtCall("w2", "write_file", `{"path":"c.go","content":"c1"}`)), chtText("2"),
	)
	ctx := context.Background()
	rvtTurn(e, a, 1, "раз", 0)
	b := e.create()
	e.must(os.MkdirAll(e.path(".fibe/runs/t1"), 0o755))
	e.write(".fibe/runs/t1/report.json", "{}")
	other, err := filepath.EvalSymlinks(t.TempDir())
	e.must(err)
	x, err := e.svc.Create(ctx, other)
	e.must(err)

	info, err := e.svc.ProjectData(ctx, e.root)
	e.must(err)
	if info.Chats != 2 || info.SnapshotBytes <= 0 {
		t.Fatalf("данные проекта: %+v", info)
	}
	e.must(e.svc.DeleteProject(ctx, e.root))
	for _, id := range []string{a, b} {
		if _, err := e.store.Session(ctx, id); err == nil {
			t.Errorf("диалог %s остался", id)
		}
	}
	if _, err := e.store.Session(ctx, x.ID); err != nil {
		t.Errorf("диалог другого проекта: %v", err)
	}
	if dirs, _ := filepath.Glob(filepath.Join(filepath.Dir(e.db), "snapshots", "*.git")); len(dirs) != 0 {
		t.Errorf("снимки остались: %v", dirs)
	}
	if e.read("a.go") != "a1" || e.read(".fibe/runs/t1/report.json") != "{}" {
		t.Error("файлы проекта тронуты")
	}
	if info, err := e.svc.ProjectData(ctx, e.root); err != nil || info.Chats != 0 || info.SnapshotBytes != 0 {
		t.Errorf("после удаления: %+v %v", info, err)
	}
	// Новый диалог проекта снова снимает снимки: прежний теневой репозиторий не в ходу.
	c := e.create()
	rvtTurn(e, c, 1, "снова", 0)
	if !rtnHasPrefix(rtnRefs(e), c) {
		t.Errorf("снимки нового диалога: %v", rtnRefs(e))
	}
}
