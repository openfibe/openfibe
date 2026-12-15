package bench

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Сценарий «Бенч с настроенными ревьюерами» (advisory-reviewers).
func TestAdvRevBenchSkipsReviewers(t *testing.T) {
	src, base, commit := brunSource(t)
	opts := brunOpts(t, src)
	opts.Config = &config.Config{DefaultLocal: "basalt", DefaultPaid: "sonnet", Modes: config.Modes{Balanced: &config.ModeSettings{Reviewers: []string{"glm"}}}}
	stub := &brunStub{}
	res, err := Run(context.Background(), stub, brunTasks(base, commit, "t1"), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(stub.specs) == 0 || res.Mode.Reviewers != nil {
		t.Fatalf("прогонов %d, режим %+v", len(stub.specs), res.Mode)
	}
	for _, s := range stub.specs {
		if !s.SkipReviewers {
			t.Fatal("бенч не выключил ревьюеров")
		}
	}
	data, err := os.ReadFile(filepath.Join(opts.OutDir, ResultFile))
	if err != nil || strings.Contains(string(data), "reviewers") {
		t.Fatalf("bench.json: %v\n%s", err, data)
	}
	if len(opts.Config.Modes.Balanced.Reviewers) != 1 {
		t.Fatal("бенч испортил конфиг")
	}
}
