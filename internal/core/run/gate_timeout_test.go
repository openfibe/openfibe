package run

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/stand"
)

func TestResolveGateTimeout(t *testing.T) {
	cfg10 := &config.Config{GateTimeoutMin: 10}
	cases := []struct {
		name string
		d    time.Duration
		cfg  *config.Config
		want time.Duration
	}{
		{"ничего не задано", 0, &config.Config{}, 5 * time.Minute},
		{"nil-конфиг", 0, nil, 5 * time.Minute},
		{"конфиг", 0, cfg10, 10 * time.Minute},
		{"флаг важнее конфига", 3 * time.Minute, cfg10, 3 * time.Minute},
		{"флаг без конфига", 300 * time.Millisecond, nil, 300 * time.Millisecond},
		{"отрицательный срок — не задан", -time.Minute, cfg10, 10 * time.Minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveGateTimeout(tc.d, tc.cfg); got != tc.want {
				t.Fatalf("ResolveGateTimeout(%s, %+v) = %s, ожидали %s", tc.d, tc.cfg, got, tc.want)
			}
		})
	}
	if DefaultGateTimeout != 5*time.Minute {
		t.Fatalf("DefaultGateTimeout = %s, ожидали 5m0s", DefaultGateTimeout)
	}
}

// gateCheck возвращает проверку gate из отчёта doctor.
func gateCheck(t *testing.T, rep *DoctorReport) DoctorCheck {
	t.Helper()
	for _, c := range rep.Checks {
		if c.Name == "gate" {
			return c
		}
	}
	t.Fatalf("в отчёте doctor нет проверки gate: %+v", rep.Checks)
	return DoctorCheck{}
}

func TestDoctorGateTimeoutIsFail(t *testing.T) {
	eng := NewEngine(nil, nil)
	start := time.Now()
	rep := eng.Doctor(context.Background(), t.TempDir(), nil, "sleep 5", 300*time.Millisecond)
	if elapsed := time.Since(start); elapsed >= 5*time.Second {
		t.Fatalf("doctor должен снять гейт по сроку, а не ждать его: %s", elapsed)
	}
	c := gateCheck(t, rep)
	if c.OK {
		t.Fatalf("гейт, не уложившийся в срок, не может быть OK: %+v", c)
	}
	if rep.OK {
		t.Fatalf("отчёт doctor с истёкшим сроком гейта не может быть OK")
	}
	for _, want := range []string{"300ms", "--gate-timeout", "gate_timeout_min"} {
		if !strings.Contains(c.Details, want) {
			t.Fatalf("текст проверки gate должен содержать %q: %q", want, c.Details)
		}
	}
}

func TestDoctorRedGateWithinTimeoutIsOK(t *testing.T) {
	eng := NewEngine(nil, nil)
	rep := eng.Doctor(context.Background(), t.TempDir(), nil, "exit 3", time.Minute)
	c := gateCheck(t, rep)
	if !c.OK {
		t.Fatalf("красный гейт, завершившийся сам, — гейт запускается (OK): %+v", c)
	}
	for _, want := range []string{"passed=false", "exit=3", "timeout=1m0s"} {
		if !strings.Contains(c.Details, want) {
			t.Fatalf("текст проверки gate должен содержать %q: %q", want, c.Details)
		}
	}
}

func TestDoctorGateTimeoutFromConfig(t *testing.T) {
	eng := NewEngine(nil, nil)
	rep := eng.Doctor(context.Background(), t.TempDir(), &config.Config{GateTimeoutMin: 10}, "true", 0)
	c := gateCheck(t, rep)
	if !c.OK || !strings.Contains(c.Details, "passed=true") || !strings.Contains(c.Details, "timeout=10m0s") {
		t.Fatalf("гейт должен запускаться со сроком из gate_timeout_min: %+v", c)
	}
	rep = eng.Doctor(context.Background(), t.TempDir(), nil, "true", 0)
	if c := gateCheck(t, rep); !strings.Contains(c.Details, "timeout=5m0s") {
		t.Fatalf("срок по умолчанию — 5 минут: %+v", c)
	}
}

// gateTimeoutEngine — движок со стабами; calls считает вызовы исполнителя.
func gateTimeoutEngine(calls *int32) *Engine {
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 1, Known: true}}
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		atomic.AddInt32(calls, 1)
		_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
		return executor.ExecResult{ExitCode: 0, Turns: 1}, nil
	}}
	return NewEngine(exec, prober)
}

func TestRunTaskPreflightTimeoutIsError(t *testing.T) {
	for _, mode := range []gate.Mode{gate.ModeRedGreen, gate.ModeRegression} {
		t.Run(string(mode), func(t *testing.T) {
			repoDir := initDemoRepo(t)
			var calls int32
			taskID := "gt-preflight-" + string(mode)
			_, err := gateTimeoutEngine(&calls).RunTask(context.Background(), RunSpec{
				TaskID:      taskID,
				RepoRoot:    repoDir,
				TaskPrompt:  "Почини Add",
				GateCmd:     "sleep 5",
				GateMode:    mode,
				FrozenTests: []string{"calc_test.go"},
				Slider:      SliderCheap,
				N:           1,
				GateTimeout: 300 * time.Millisecond,
				Config:      testConfig(),
			})
			if !errors.Is(err, gate.ErrGateTimeout) {
				t.Fatalf("истёкший срок предполётного гейта — ошибка gate.ErrGateTimeout, получили %v", err)
			}
			msg := err.Error()
			for _, want := range []string{"300ms", "--gate-timeout", "gate_timeout_min"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("ошибка должна содержать %q: %q", want, msg)
				}
			}
			if strings.Contains(msg, "does not pass the gate") {
				t.Fatalf("истёкший срок не должен выдаваться за красный базовый коммит: %q", msg)
			}
			if n := atomic.LoadInt32(&calls); n != 0 {
				t.Fatalf("исполнитель не должен вызываться до прохождения предполётной проверки, вызовов: %d", n)
			}
			if _, statErr := os.Stat(filepath.Join(repoDir, ".fibe", "runs", taskID)); !os.IsNotExist(statErr) {
				t.Fatalf("каталог прогона не должен создаваться при ошибке предполётной проверки: %v", statErr)
			}
		})
	}
}

func TestRunTaskReportsGateTimeout(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		cfgMin  int
		wantSec float64
	}{
		{"из конфига", 0, 10, 600},
		{"флаг важнее конфига", 3 * time.Minute, 10, 180},
		{"по умолчанию", 0, 0, 300},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repoDir := initDemoRepo(t)
			cfg := testConfig()
			cfg.GateTimeoutMin = tc.cfgMin
			var calls int32
			rep, err := gateTimeoutEngine(&calls).RunTask(context.Background(), RunSpec{
				TaskID:      "gt-report-" + string(rune('a'+i)),
				RepoRoot:    repoDir,
				TaskPrompt:  "Почини Add",
				GateCmd:     "grep -q 'a + b' calc.go",
				GateMode:    gate.ModeRedGreen,
				FrozenTests: []string{"calc_test.go"},
				Slider:      SliderCheap,
				N:           1,
				GateTimeout: tc.timeout,
				Config:      cfg,
			})
			if err != nil {
				t.Fatalf("RunTask: %v", err)
			}
			if rep.GateTimeoutSec != tc.wantSec {
				t.Fatalf("GateTimeoutSec = %v, ожидали %v", rep.GateTimeoutSec, tc.wantSec)
			}
			data, rErr := os.ReadFile(filepath.Join(rep.RunDir, "report.json"))
			if rErr != nil {
				t.Fatalf("чтение report.json: %v", rErr)
			}
			var onDisk map[string]any
			if err := json.Unmarshal(data, &onDisk); err != nil {
				t.Fatalf("разбор report.json: %v", err)
			}
			if got, ok := onDisk["gate_timeout_sec"].(float64); !ok || got != tc.wantSec {
				t.Fatalf("gate_timeout_sec в report.json = %v, ожидали %v", onDisk["gate_timeout_sec"], tc.wantSec)
			}
		})
	}
}

// methodCalls сообщает, вызывает ли метод Engine с именем method функцию callee.
func methodCalls(t *testing.T, file *ast.File, method, callee string) bool {
	t.Helper()
	for _, d := range file.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || fd.Name.Name != method || fd.Body == nil {
			continue
		}
		found := false
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if ce, ok := n.(*ast.CallExpr); ok {
				if id, ok := ce.Fun.(*ast.Ident); ok && id.Name == callee {
					found = true
				}
			}
			return true
		})
		return found
	}
	t.Fatalf("метод %s не найден в run.go", method)
	return false
}

// Тест исходников: срок гейта выбирается одной функцией в RunTask и Doctor, зашитых сроков нет.
func TestGateTimeoutIsResolvedInOnePlace(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "run.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("разбор run.go: %v", err)
	}
	for _, m := range []string{"RunTask", "Doctor"} {
		if !methodCalls(t, file, m, "ResolveGateTimeout") {
			t.Fatalf("%s должен выбирать срок гейта через ResolveGateTimeout", m)
		}
	}
	src, err := os.ReadFile("run.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^.*\b[25]\s*\*\s*time\.Minute.*$`)
	for _, line := range re.FindAllString(string(src), -1) {
		if !strings.Contains(line, "DefaultGateTimeout") {
			t.Fatalf("зашитый срок вне DefaultGateTimeout: %q", strings.TrimSpace(line))
		}
	}
}
