package selector

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// fix-agent-files: файл зонда учитывается, только если это обычный файл.

const hostSecret = "HOST-SECRET-do-not-leak"

func probeLinkOpts(base string) ProbeOptions {
	return ProbeOptions{
		TaskID:       "plink",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 60 * time.Second,
	}
}

func hasString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestRunBlindProbesSymlinkToHostFileIsSkipped(t *testing.T) {
	repo, base := initFilterRepo(t)
	secret := filepath.Join(t.TempDir(), "id_secret")
	// Цель ссылки — корректный Go-тест: без проверки типа он собрался бы и попал в матрицу.
	hostFile := "package demo_test\n\n// " + hostSecret + "\n\nimport \"testing\"\n\nfunc TestHostFile(t *testing.T) {}\n"
	if err := os.WriteFile(secret, []byte(hostFile), 0o600); err != nil {
		t.Fatal(err)
	}
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := os.Symlink(secret, filepath.Join(req.WorkDir, "fibe_probe_01_test.go")); err != nil {
			t.Errorf("ссылка: %v", err)
		}
		writeIn(t, req.WorkDir, "fibe_probe_02_test.go", filterPassProbe)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	pm, err := RunBlindProbes(context.Background(), repo, ex, probeLinkOpts(base))
	if err != nil {
		t.Fatalf("ссылка вместо зонда — не ошибка шага: %v", err)
	}
	if !hasString(pm.SkippedFiles, "fibe_probe_01_test.go") {
		t.Fatalf("ссылка должна попасть в skipped_files: %v", pm.SkippedFiles)
	}
	if _, ok := pm.Files["fibe_probe_01_test.go"]; ok {
		t.Fatalf("ссылка не должна попасть в матрицу")
	}
	for name, data := range pm.Files {
		if strings.Contains(string(data), hostSecret) {
			t.Fatalf("содержимое цели ссылки попало в зонд %s", name)
		}
	}
	if got := pm.Results["fibe_probe_02_test.go"][1]; got != "pass" {
		t.Fatalf("обычный зонд должен оцениваться как обычно: %q", got)
	}
}

func TestRunBlindProbesSymlinkToDirIsSkipped(t *testing.T) {
	repo, base := initFilterRepo(t)
	dir := t.TempDir()
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if err := os.Symlink(dir, filepath.Join(req.WorkDir, "fibe_probe_01_test.go")); err != nil {
			t.Errorf("ссылка: %v", err)
		}
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	pm, err := RunBlindProbes(context.Background(), repo, ex, probeLinkOpts(base))
	if err != nil {
		t.Fatalf("ссылка на каталог — не ошибка шага: %v", err)
	}
	if !hasString(pm.SkippedFiles, "fibe_probe_01_test.go") {
		t.Fatalf("ссылка на каталог должна попасть в skipped_files: %+v", pm)
	}
	if len(pm.FileNames) != 0 || len(pm.Files) != 0 {
		t.Fatalf("матрица не должна содержать файлов: %+v", pm.FileNames)
	}
}
