package app

import (
	"context"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// chat-permissions: привязка окна меняет режим разрешений диалога, а снимок
// говорит, доступна ли песочница.
func TestChatAPIPermissions(t *testing.T) {
	ctx := context.Background()
	core := relOpen(t, "http://127.0.0.1:1")
	api := &ChatAPI{svc: core.Chat}
	x, err := api.Create(ctx, relGitRepo(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := api.SetPermissions(ctx, x.ID, chat.PermDeny); err != nil {
		t.Fatal(err)
	}
	st, err := api.Open(ctx, x.ID)
	if err != nil || st.Session.Permissions != chat.PermDeny || st.SandboxReady {
		t.Fatalf("снимок: %q %v %v", st.Session.Permissions, st.SandboxReady, err)
	}
	if err := api.SetPermissions(ctx, x.ID, chat.PermSandbox); err == nil {
		t.Error("Sandbox без раздела sandbox принят")
	}
}
