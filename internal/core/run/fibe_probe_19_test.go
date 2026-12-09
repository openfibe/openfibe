package run_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/stand"
)

type p19Prober struct{}

func (p19Prober) Probe(_ context.Context, _ config.Profile) (*stand.ProbeResult, error) {
	return &stand.ProbeResult{ModelID: "m", Family: "qwen", OptimalJobs: 1, Known: true}, nil
}

// Зонд: метод Doctor не задаёт Cheap — native без claude отказ с подсказкой.
func TestProbeDoctorMethodIsNotCheap(t *testing.T) {
	dir := t.TempDir()
	for _, b := range []string{"git", "go"} {
		if err := os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	cfg := &config.Config{
		DefaultLocal: "basalt",
		Profiles: map[string]config.Profile{
			"basalt": {Name: "basalt", Kind: config.KindLocalStand, Family: "qwen", Lane: config.LaneFree, BaseURL: "http://127.0.0.1:8004", Executor: config.ExecutorNative},
		},
	}
	rep := run.NewEngine(nil, p19Prober{}).Doctor(context.Background(), "", cfg, "", 0)
	for _, c := range rep.Checks {
		if c.Name == "cli:claude" {
			if c.OK || !strings.Contains(c.Details, "fibe doctor --cheap") {
				t.Fatalf("%+v", c)
			}
			return
		}
	}
	t.Fatal("нет cli:claude")
}
