package run

import (
	"os"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/testgo"
)

// Дочерний go этих тестов не засоряет кэш сборки — см. testgo.Main.
func TestMain(m *testing.M) {
	codextest.Main() // процесс-подделка codex до тестов не доходит
	os.Exit(testgo.Main(m))
}
