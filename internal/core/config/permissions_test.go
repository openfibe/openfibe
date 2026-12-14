package config

import (
	"strings"
	"testing"
)

// chat-permissions, спека app-settings «Режим разрешений новых диалогов»:
// четыре значения, неизвестное отклоняется с перечнем.
func TestAppNewChatPermissions(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"ask", "allow", "deny", "sandbox"} {
		_, f, err := LoadApp(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := SaveApp(dir, f.Version, []Edit{{Key: []string{"new_chat_permissions"}, Value: v}}); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
		if s, _, err := LoadApp(dir); err != nil || s.NewChatPermissions != v {
			t.Fatalf("%s: %+v %v", v, s, err)
		}
	}
	_, f, _ := LoadApp(dir)
	_, err := SaveApp(dir, f.Version, []Edit{{Key: []string{"new_chat_permissions"}, Value: "yolo"}})
	if err == nil || !strings.Contains(err.Error(), "allowed: ask, allow, deny, sandbox") {
		t.Errorf("неизвестный режим: %v", err)
	}
}
