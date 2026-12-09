package run_test

import (
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/run"
)

func hasCyrillic(s string) bool {
	for _, r := range s {
		if r >= 0x0400 && r <= 0x04FF {
			return true
		}
	}
	return false
}

// Зонд: ValidateTaskID — английский текст, %q подставляет идентификатор, без кириллицы.
func TestProbeValidateTaskIDEnglish(t *testing.T) {
	for _, id := range []string{"", "-x", "a..b", "a.", "x.lock", "a b"} {
		err := run.ValidateTaskID(id)
		if err == nil {
			t.Fatalf("id %q: ожидали ошибку", id)
		}
		if !strings.HasPrefix(err.Error(), "invalid task identifier ") || hasCyrillic(err.Error()) {
			t.Fatalf("id %q: %q", id, err)
		}
		if !strings.Contains(err.Error(), `"`+id+`"`) {
			t.Fatalf("id %q не подставлен через %%q: %q", id, err)
		}
		if !strings.HasSuffix(err.Error(), "starting with a letter or a digit") {
			t.Fatalf("хвост сообщения: %q", err)
		}
	}
	if err := run.ValidateTaskID("ok-1.2_x"); err != nil {
		t.Fatal(err)
	}
}
