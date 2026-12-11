package testauthor

import (
	"os"
	"testing"

	"github.com/openfibe/openfibe/internal/testgo"
)

// Дочерний go этих тестов не засоряет кэш сборки — см. testgo.Main.
func TestMain(m *testing.M) { os.Exit(testgo.Main(m)) }
