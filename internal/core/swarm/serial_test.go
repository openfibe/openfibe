package swarm

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// Change swarm-unknown-toolchain 1.2 и serial-commands 1.2, спека project-toolchain
// «Команды проекта по одной». Профиль без executor — cli: очередь держит кандидат целиком.

// serialRun гонит рой и возвращает журнал событий: «start» — кандидат начался,
// «gate» — его гейт выполнился.
func serialRun(t *testing.T, tc *toolchain.Toolchain, jobs int, paid *config.Profile) []string {
	t.Helper()
	repo, baseSHA, manifest := initSwarmRepo(t)
	logPath := filepath.Join(t.TempDir(), "events.log")
	var mu sync.Mutex
	add := func(ev string) {
		mu.Lock()
		defer mu.Unlock()
		f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		_, _ = f.WriteString(ev + "\n")
	}
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		add("start")
		time.Sleep(80 * time.Millisecond)
		if err := os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644); err != nil {
			return executor.ExecResult{}, err
		}
		return executor.ExecResult{}, nil
	}}
	_, err := NewRunner(repo, exec).RunBestOfN(context.Background(), BestOfNOptions{
		TaskID:           "serial",
		TaskPrompt:       "fix Add",
		FrozenBase:       baseSHA,
		Manifest:         manifest,
		GateMode:         gate.ModeRegression,
		GateCmd:          "echo gate >> " + logPath,
		GateTimeout:      30 * time.Second,
		LocalProfile:     config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4"},
		ExtraPaidProfile: paid,
		N:                2,
		OptimalJobs:      jobs,
		Toolchain:        tc,
	})
	if err != nil {
		t.Fatalf("RunBestOfN: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(data))
}

// Сценарий «Проверка занимает общий Docker»: второй кандидат начинается только после гейта первого.
func TestSerialToolchainRunsCandidatesOneByOne(t *testing.T) {
	got := serialRun(t, &toolchain.Toolchain{Name: "custom", Serial: true}, 3, nil)
	want := "start gate start gate"
	if strings.Join(got, " ") != want {
		t.Fatalf("events = %v, want %q", got, want)
	}
}

// Сценарий «Платный кандидат»: он не работает одновременно с локальным.
func TestSerialToolchainPaidCandidateWaitsForLocal(t *testing.T) {
	paid := &config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid, Model: "sonnet"}
	got := serialRun(t, &toolchain.Toolchain{Name: "custom", Serial: true}, 3, paid)
	want := "start gate start gate start gate"
	if strings.Join(got, " ") != want {
		t.Fatalf("events = %v, want %q", got, want)
	}
}

// Без serial параллельность прежняя: оба кандидата стартуют до первого гейта.
func TestNonSerialToolchainKeepsParallelism(t *testing.T) {
	got := serialRun(t, &toolchain.Toolchain{Name: "custom"}, 2, nil)
	if len(got) != 4 || got[0] != "start" || got[1] != "start" {
		t.Fatalf("events = %v, want both candidates started before the first gate", got)
	}
}
