package codex_test

import (
	"os"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
)

func TestMain(m *testing.M) {
	codextest.Main()
	os.Exit(m.Run())
}
