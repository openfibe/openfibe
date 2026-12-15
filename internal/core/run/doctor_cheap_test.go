package run

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
)

// dcPath подменяет PATH каталогом с исполняемыми заглушками названных программ.
func dcPath(t *testing.T, bins ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	return dir
}

// dcConfig — конфигурация с локальным профилем на исполнителе exec ("" — по умолчанию).
func dcConfig(exec string) *config.Config {
	cfg := testConfig()
	p := cfg.Profiles[cfg.DefaultLocal]
	p.Executor = exec
	cfg.Profiles[cfg.DefaultLocal] = p
	return cfg
}

func dcDoctor(cfg *config.Config, cheap bool) *DoctorReport {
	return NewEngine(nil, uxProber()).DoctorWith(context.Background(), DoctorOptions{Config: cfg, Cheap: cheap})
}

func dcClaude(t *testing.T, rep *DoctorReport) DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == "cli:claude" {
			return c
		}
	}
	t.Fatalf("в отчёте doctor нет проверки cli:claude: %+v", rep.Checks)
	return DoctorCheck{}
}

func TestDoctorCheapNativeWithoutClaude(t *testing.T) {
	dcPath(t, "git", "go")
	rep := dcDoctor(dcConfig(config.ExecutorNative), true)
	c := dcClaude(t, rep)
	if !c.OK || !strings.Contains(c.Details, "not needed") {
		t.Fatalf("--cheap с native без claude: проверка должна быть успешной с текстом not needed: %+v", c)
	}
	if !rep.OK {
		t.Fatalf("отчёт должен быть успешным: %+v", rep.Checks)
	}
}

func TestDoctorNativeWithoutClaudeNeedsFlag(t *testing.T) {
	dcPath(t, "git", "go")
	rep := dcDoctor(dcConfig(config.ExecutorNative), false)
	c := dcClaude(t, rep)
	if c.OK {
		t.Fatalf("без --cheap claude обязателен: %+v", c)
	}
	for _, want := range []string{"not found in PATH", "fibe run", "fibe bench", "fibe doctor --cheap"} {
		if !strings.Contains(c.Details, want) {
			t.Fatalf("текст отказа должен содержать %q: %q", want, c.Details)
		}
	}
	if rep.OK {
		t.Fatal("отчёт без claude и без --cheap не может быть успешным")
	}
}

func TestDoctorCheapCLIExecutorStillNeedsClaude(t *testing.T) {
	dcPath(t, "git", "go")
	noLocal := dcConfig(config.ExecutorCLI) // берётся первый бесплатный профиль
	noLocal.DefaultLocal = ""
	cases := map[string]*config.Config{
		"cli явно":          dcConfig(config.ExecutorCLI),
		"нет default_local": noLocal,
		"нет конфигурации":  nil,
		"профиль не найден": {DefaultLocal: "нет-такого", Profiles: map[string]config.Profile{}},
		"native не у default": func() *config.Config {
			cfg := dcConfig(config.ExecutorCLI)
			other := cfg.Profiles[cfg.DefaultLocal]
			other.Executor = config.ExecutorNative
			cfg.Profiles["other"] = other
			return cfg
		}(),
	}
	for name, cfg := range cases {
		for _, cheap := range []bool{true, false} {
			rep := dcDoctor(cfg, cheap)
			c := dcClaude(t, rep)
			if c.OK || !strings.Contains(c.Details, "not found in PATH") {
				t.Fatalf("%s (cheap=%v): ожидали отказ not found in PATH: %+v", name, cheap, c)
			}
			if strings.Contains(c.Details, "--cheap") {
				t.Fatalf("%s (cheap=%v): подсказка о --cheap здесь неверна: %q", name, cheap, c.Details)
			}
			if rep.OK {
				t.Fatalf("%s (cheap=%v): отчёт не может быть успешным", name, cheap)
			}
		}
	}
}

func TestDoctorCheapWithClaudeShowsPath(t *testing.T) {
	dir := dcPath(t, "git", "go", "claude")
	for _, cheap := range []bool{true, false} {
		rep := dcDoctor(dcConfig(config.ExecutorNative), cheap)
		c := dcClaude(t, rep)
		if !c.OK || c.Details != filepath.Join(dir, "claude") {
			t.Fatalf("cheap=%v: ожидали успех с путём %s: %+v", cheap, filepath.Join(dir, "claude"), c)
		}
		if !rep.OK {
			t.Fatalf("cheap=%v: отчёт должен быть успешным: %+v", cheap, rep.Checks)
		}
	}
}

func TestDoctorCheapKeepsGitAndGoRequired(t *testing.T) {
	dcPath(t)
	rep := dcDoctor(dcConfig(config.ExecutorNative), true)
	for _, c := range rep.Checks {
		if (c.Name == "cli:git" || c.Name == "cli:go") && (c.OK || c.Details != "not found in PATH") {
			t.Fatalf("--cheap не смягчает проверку %s: %+v", c.Name, c)
		}
	}
	if rep.OK {
		t.Fatal("отчёт без git и go не может быть успешным")
	}
}

// Сценарий «Режим cheap без claude и без поля executor».
func TestDoctorCheapDefaultExecutorNeedsNoClaude(t *testing.T) {
	dcPath(t, "git", "go")
	if c := dcClaude(t, dcDoctor(dcConfig(""), true)); !c.OK || !strings.Contains(c.Details, "not needed") {
		t.Fatalf("исполнитель по умолчанию: %+v", c)
	}
}
