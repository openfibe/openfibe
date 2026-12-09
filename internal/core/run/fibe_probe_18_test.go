package run_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

type p18Prober struct{ err error }

func (p p18Prober) Probe(_ context.Context, _ config.Profile) (*stand.ProbeResult, error) {
	if p.err != nil {
		return nil, p.err
	}
	return &stand.ProbeResult{ModelID: "m", Family: "qwen", OptimalJobs: 1, Known: true}, nil
}

// Зонд: --cheap смягчает только claude; упавший стенд по-прежнему валит отчёт,
// а отсутствие git остаётся отказом.
func TestProbeDoctorCheapDoesNotMaskOtherFailures(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	cfg := &config.Config{
		DefaultLocal: "basalt",
		Profiles: map[string]config.Profile{
			"basalt": {Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Executor: config.ExecutorNative},
		},
	}
	rep := run.NewEngine(nil, p18Prober{err: errors.New("down")}).DoctorWith(context.Background(), run.DoctorOptions{Config: cfg, Cheap: true})
	got := map[string]run.DoctorCheck{}
	for _, c := range rep.Checks {
		got[c.Name] = c
	}
	if c := got["cli:claude"]; !c.OK {
		t.Fatalf("claude: %+v", c)
	}
	if c := got["cli:git"]; c.OK || c.Details != "not found in PATH" {
		t.Fatalf("git: %+v", c)
	}
	if c := got["stand"]; c.OK {
		t.Fatalf("stand: %+v", c)
	}
	if rep.OK {
		t.Fatal("отчёт не может быть успешным")
	}
}
