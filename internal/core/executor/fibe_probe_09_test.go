package executor_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Зонд: пробельный base_url любого вида отвергается без запуска процесса.
func TestProbe09WhitespaceURLNoStart(t *testing.T) {
	dir := t.TempDir()
	mark := filepath.Join(dir, "started")
	bin := filepath.Join(dir, "a.sh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\ncat >/dev/null\n: > '"+mark+"'\necho '{\"result\":\"ok\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"\t", " \n ", "   "} {
		p := config.Profile{Name: "p", Model: "m", Kind: config.KindLocalStand, BaseURL: u}
		for _, mode := range []executor.Mode{executor.ModeImplement, executor.ModeReadOnly} {
			_, err := executor.NewCLIExecutor(bin).Run(context.Background(), executor.ExecRequest{WorkDir: dir, Prompt: "x", Profile: p, Mode: mode, Timeout: 10 * time.Second})
			if err == nil || !strings.Contains(err.Error(), "base_url") {
				t.Errorf("%q: %v", u, err)
			}
			if _, e := os.Stat(mark); e == nil {
				t.Fatalf("%q: процесс запущен", u)
			}
		}
	}
}
