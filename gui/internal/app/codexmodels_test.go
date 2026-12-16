package app

// change codex-subscription, 5.1: CodexModels отдаёт окну видимые модели codex
// без обращения к модели; скрытые не показывает, почта наружу не выходит.

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

func TestCodexModels(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{App: codextest.App{Models: `{"data":[
		{"model":"gpt-6","displayName":"GPT-6","hidden":false,"isDefault":true},
		{"model":"old","displayName":"Old","hidden":true,"isDefault":false}]}`}})
	api, _ := NewSettingsAPI()
	got, err := api.CodexModels(context.Background(), bin)
	if err != nil || len(got) != 1 || got[0].ID != "gpt-6" || strings.Contains(got[0].Name, "someone@example.com") {
		t.Fatalf("модели: %+v %v", got, err)
	}
	// Сценарий «Вход не выполнен»: причина называет команду входа.
	bin = codextest.Install(t, codextest.Script{App: codextest.App{Account: `{"account":null}`}})
	if _, err := api.CodexModels(context.Background(), bin); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Errorf("err = %v", err)
	}
}
