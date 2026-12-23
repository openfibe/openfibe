package run

import (
	"context"
	"errors"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/toolchain"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGreenBaseReuse(t *testing.T) {
	dir := t.TempDir()
	s := RunSpec{RepoRoot: dir, GateCmd: "./check", GateTimeout: time.Minute, GateMode: gate.ModeRedGreen, Toolchain: &toolchain.Toolchain{Name: "go"}}
	if err := os.WriteFile(filepath.Join(dir, "check"), []byte("#!/bin/sh\necho run >> count\nexit \"$BASE_TEST_EXIT\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var c greenBase
	ctx := context.Background()
	t.Setenv("BASE_TEST_EXIT", "1")
	for i := 0; i < 2; i++ {
		if r, e := c.check(ctx, s, dir, "a"); e != nil || r.Passed {
			t.Fatal(r, e)
		}
	}
	t.Setenv("BASE_TEST_EXIT", "0")
	first, e := c.check(ctx, s, dir, "a")
	if !errors.Is(e, gate.ErrBaseGreen) {
		t.Fatal(e)
	}
	r, e := c.check(ctx, s, dir, "a")
	if !errors.Is(e, gate.ErrBaseGreen) || r.Duration != first.Duration {
		t.Fatal(r, e)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, e := c.check(cancelled, s, dir, "a"); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	t.Setenv("BASE_TEST_OTHER", "changed")
	for _, sha := range []string{"a", "b"} {
		if _, e := c.check(ctx, s, dir, sha); !errors.Is(e, gate.ErrBaseGreen) {
			t.Fatal(e)
		}
	}
	s.FrozenTests = []string{"x"}
	if _, e := c.check(ctx, s, dir, "b"); !errors.Is(e, gate.ErrBaseGreen) {
		t.Fatal(e)
	}
	data, err := os.ReadFile(filepath.Join(dir, "count"))
	if err != nil || string(data) != "run\nrun\nrun\nrun\nrun\nrun\n" {
		t.Fatal(string(data), err)
	}
}
