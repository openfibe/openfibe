package stand

// Тестовый бинарник пакета играет подделку codex до тестов (change codex-subscription,
// 5.1): см. codextest.

import (
	"os"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

func TestMain(m *testing.M) {
	codextest.Main() // процесс-подделка codex до тестов не доходит
	os.Exit(m.Run())
}
