package codex_test

// Правка по ревью complete-token-accounting: ключ модели попытки — имя
// профиля, как у чата и остальных исполнителей.

import (
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

func TestTPCodexModelKeyIsProfileName(t *testing.T) {
	bin := codextest.Install(t, codextest.Script{Steps: print(message, okTurn)})
	req, l := tpRequestWithSink(t, bin)
	req.Profile.Name = "quality"
	mustRun(t, req)
	if g := l.Groups(); len(g) != 1 || g[0].Model != "quality" {
		t.Fatalf("ключ модели: %+v", g)
	}
}
