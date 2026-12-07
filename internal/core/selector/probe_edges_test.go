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

// fix-gate-git-edges: ошибка сборки по итоговой строке, экранирование каталога зонда.

func TestIsBuildFailureOnlyFinalLine(t *testing.T) {
	cases := []struct {
		out  string
		want bool
	}{
		{"--- FAIL: TestProbe (0.00s)\n    probe_test.go:10: build failed: нет поля\nFAIL\nFAIL\texample.com/demo\t0.01s\n", false},
		{"--- FAIL: TestProbe (0.00s)\n    probe_test.go:10: шаг [setup failed] в логе\nFAIL\texample.com/demo\t0.01s\n", false},
		{"# example.com/demo\n./calc.go:3:1: syntax error\nFAIL\texample.com/demo [build failed]\nFAIL\n", true},
		{"FAIL\texample.com/demo/sub [setup failed]\n", true},
		{"FAIL example.com/demo [build failed]\n", true},
	}
	for _, c := range cases {
		if got := isBuildFailure(c.out); got != c.want {
			t.Errorf("isBuildFailure(%q) = %v, want %v", c.out, got, c.want)
		}
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{
		"./pkg":        "'./pkg'",
		"./odd dir;x":  "'./odd dir;x'",
		"./a'b":        `'./a'\''b'`,
		"./$(touch m)": "'./$(touch m)'",
	}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProbeCellCmdQuotesPackage(t *testing.T) {
	cmd := probeCellCmd("odd dir;x/fibe_probe_01_test.go", []byte(filterPassProbe))
	if !strings.Contains(cmd, "'./odd dir;x'") || !strings.Contains(cmd, "-run '^(TestProbePassNegative)$'") {
		t.Fatalf("каталог зонда должен быть в кавычках, фильтр -run на месте: %q", cmd)
	}
	if root := probeCellCmd("fibe_probe_01_test.go", []byte(filterPassProbe)); !strings.HasSuffix(root, " .") {
		t.Fatalf("зонд в корне пакета — пакет «.»: %q", root)
	}
}

func TestRunBlindProbesOddDirDoesNotRunShell(t *testing.T) {
	repo, base := initFilterRepo(t)
	marker := filepath.Join(t.TempDir(), "PWNED")
	t.Setenv("FIBE_PROBE_MARK", marker)
	rel := "odd;touch $FIBE_PROBE_MARK/fibe_probe_01_test.go"
	ex := &stubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeIn(t, req.WorkDir, rel, "package odd_test\n\nimport \"testing\"\n\nfunc TestOdd(t *testing.T) {}\n")
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	_, err := RunBlindProbes(context.Background(), repo, ex, ProbeOptions{
		TaskID:       "odd",
		TaskPrompt:   "Clamp обрезает отрицательные до 0",
		FrozenBase:   base,
		AuthorFamily: "qwen",
		ProbeProfile: config.Profile{Name: "claude-sonnet", Family: "claude"},
		Groups: []UniqueGroup{
			{Label: "A", Representative: swarm.CandidateResult{Index: 1, GatePassed: true, Patch: clampPatch}},
		},
		GateTimeout: 60 * time.Second,
	})
	_ = err // ячейка может быть compile_error или fail — важно, что шелл не исполнил хвост имени
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatalf("имя каталога зонда исполнилось оболочкой: создан %s", marker)
	}
}
