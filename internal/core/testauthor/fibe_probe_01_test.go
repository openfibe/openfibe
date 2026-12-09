package testauthor

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Отказ по сроку гейта сохраняет Patch, CommitSHA обнуляется.
func TestProbe01GateTimeoutKeepsPatch(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{"calc_ta_test.go": redTest}, executor.ExecResult{})
	o := opts(repoDir, base, "ta-p1", "sleep 5")
	o.GateTimeout = 300 * time.Millisecond
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, o)
	if err != nil {
		t.Fatal(err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "timed out") {
		t.Fatalf("ожидали отказ по сроку: %v %q", a.Accepted, a.Failure)
	}
	if a.CommitSHA != "" {
		t.Fatalf("CommitSHA должен быть пуст: %q", a.CommitSHA)
	}
	if !strings.Contains(a.Patch, "calc_ta_test.go") || !strings.Contains(a.Patch, "TestAddTA") {
		t.Fatalf("Patch должен сохраняться при отказе по сроку гейта: %q", a.Patch)
	}
}
