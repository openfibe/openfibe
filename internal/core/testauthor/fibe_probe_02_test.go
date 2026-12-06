package testauthor

import (
	"context"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
)

// Синтаксическая ошибка — отказ до коммита: Patch и CommitSHA пусты.
func TestProbe02SyntaxErrorEmptyPatch(t *testing.T) {
	repoDir, base := initRepo(t)
	ex := writer(map[string]string{
		"calc_ta_test.go": redTest,
		"pkg/bad_test.go": "package pkg\n\nfunc TestBad(t *testing.T) {\n",
	}, executor.ExecResult{})
	a, err := Run(context.Background(), gitx.NewRepo(repoDir), ex, opts(repoDir, base, "ta-p2", goGate))
	if err != nil {
		t.Fatal(err)
	}
	if a.Accepted || !strings.Contains(a.Failure, "синтаксическая ошибка") {
		t.Fatalf("ожидали синтаксическую ошибку: %v %q", a.Accepted, a.Failure)
	}
	if a.Patch != "" || a.CommitSHA != "" {
		t.Fatalf("до коммита Patch и CommitSHA пусты: patch=%q sha=%q", a.Patch, a.CommitSHA)
	}
}
