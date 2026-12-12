package chat_test

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/config"
)

// add-gui 5.8, спека app-settings «Где живут настройки»: модель оркестратора новых
// диалогов — из настроек приложения; оркестратор режима важнее, неизвестный профиль не берётся.
func TestNewChatOrchestratorSetting(t *testing.T) {
	ctx := context.Background()
	pick := "other"
	e := chtNew(t, chtNewStand(t, chtSteps()), func(o *chat.Options) {
		o.Orchestrator = func() string { return pick }
	})
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Model != "other" {
		t.Fatalf("из настроек: %+v %v", x, err)
	}
	pick = "gone"
	if x, err := e.svc.Create(ctx, e.root); err != nil || x.Model != "local" {
		t.Fatalf("неизвестный профиль: %+v %v", x, err)
	}
	pick = "other"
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
