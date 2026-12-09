package run_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

type p17Prober struct{}

func (p17Prober) Probe(_ context.Context, _ config.Profile) (*stand.ProbeResult, error) {
	return &stand.ProbeResult{ModelID: "m", Family: "qwen", OptimalJobs: 1, Known: true}, nil
}

func p17Cfg(exec string) *config.Config {
	return &config.Config{
		DefaultLocal: "basalt",
		Profiles: map[string]config.Profile{
			"basalt": {Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Executor: exec},
		},
	}
}

// Зонд: точные тексты проверки cli:claude при native без claude.
func TestProbeDoctorCheapExactMessages(t *testing.T) {
	dir := t.TempDir()
	for _, b := range []string{"git", "go"} {
		if err := os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	e := run.NewEngine(nil, p17Prober{})
	for cheap, want := range map[bool]struct {
		ok   bool
		text string
	}{
		true:  {true, "not found in PATH; not needed for --cheap with the native executor"},
		false: {false, `not found in PATH; without it only "fibe run" and "fibe bench" with --cheap work (check that mode with "fibe doctor --cheap")`},
	} {
		rep := e.DoctorWith(context.Background(), run.DoctorOptions{Config: p17Cfg(config.ExecutorNative), Cheap: cheap})
		for _, c := range rep.Checks {
			if c.Name != "cli:claude" {
				continue
			}
			if c.OK != want.ok || c.Details != want.text {
				t.Fatalf("cheap=%v: %+v", cheap, c)
			}
			return
		}
		t.Fatalf("нет cli:claude")
	}
}
