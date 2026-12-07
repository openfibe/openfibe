package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fix-select-cli (ревью f6183b3): ошибка ядра, уже начинающаяся с имени команды,
// печатается командой без второго префикса.

func TestCmdSelectCoreErrorSinglePrefix(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	runDir := filepath.Join(repo, ".fibe", "runs", "demo")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runDir, "report.json"), []byte(`{"task_id":"demo","status":"READY_FOR_REVIEW"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stderr := captureStderr(t, func() int { return cmdSelect([]string{"demo", "--repo", repo}) })
	if code != 1 {
		t.Fatalf("ошибка выполнения — код 1, получили %d: %s", code, stderr)
	}
	if !strings.HasPrefix(stderr, "fibe select demo: прогон находится в статусе READY_FOR_REVIEW") || strings.Contains(stderr, "fibe select: fibe select") {
		t.Fatalf("ошибка ядра должна печататься с одним префиксом команды:\n%s", stderr)
	}
}

func TestCmdRunCoreErrorSinglePrefix(t *testing.T) {
	scHome(t)
	jcSetJournal(t)
	repo := t.TempDir()
	code, stderr := captureStderr(t, func() int {
		return cmdRun([]string{"--repo", repo, "--id", "demo", "--prompt", "задача", "--gate", "true", "--skill", "nope"})
	})
	if code != 1 {
		t.Fatalf("ошибка выполнения — код 1, получили %d: %s", code, stderr)
	}
	if !strings.HasPrefix(stderr, "fibe run: ") || strings.Contains(stderr, "fibe run: fibe run") || !strings.Contains(stderr, "nope") {
		t.Fatalf("ошибка ядра должна печататься с одним префиксом команды:\n%s", stderr)
	}
}
