package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// Тесты change'а swarm-unknown-toolchain: проба набора в движке (design §3, §6).

func tryEngine() *Engine { return NewEngine(nil, tcrProber()) }

func tryRepo(t *testing.T) string {
	t.Helper()
	return tcrRepo(t, map[string]string{".gitignore": "deps/\n", "a.txt": "a\n"})
}

func trySpec(repo string, tc config.ToolchainConfig) TrySpec {
	return TrySpec{TaskID: "try", RepoRoot: repo, BaseRef: "main", Toolchain: tc, GateTimeout: 30 * time.Second}
}

func tryTC(check string) config.ToolchainConfig {
	return config.ToolchainConfig{Name: "custom", Check: check, Tests: []string{"t/**"}}
}

// Зелёная проба: подготовка, затем проверка в подготовленной копии; копия удалена.
func TestTryToolchainGreen(t *testing.T) {
	repo := tryRepo(t)
	tc := tryTC("test -f deps/lib.txt")
	tc.Setup = "mkdir -p deps && echo lib > deps/lib.txt"
	tc.Deps = []string{"deps"}
	res, err := tryEngine().TryToolchain(context.Background(), trySpec(repo, tc))
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if !res.Passed || res.Step != "check" || res.ExitCode != 0 || res.TimedOut || res.Command != "test -f deps/lib.txt" {
		t.Fatalf("result = %+v", res)
	}
	if res.Duration <= 0 {
		t.Fatalf("duration = %v", res.Duration)
	}
	tcrNoWorktrees(t, repo)
}

// Проверка на базе вернула 1: красный итог без ошибки, вывод сохранён.
func TestTryToolchainExitCode1(t *testing.T) {
	repo := tryRepo(t)
	res, err := tryEngine().TryToolchain(context.Background(), trySpec(repo, tryTC("echo boom; exit 1")))
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || res.Step != "check" || res.ExitCode != 1 || res.TimedOut || !strings.Contains(res.Output, "boom") {
		t.Fatalf("result = %+v", res)
	}
	tcrNoWorktrees(t, repo)
}

// Команды нет: код 127 — итог пробы, не ошибка.
func TestTryToolchainExitCode127(t *testing.T) {
	repo := tryRepo(t)
	res, err := tryEngine().TryToolchain(context.Background(), trySpec(repo, tryTC("fibe-no-such-command-xyz")))
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || res.Step != "check" || res.ExitCode != 127 {
		t.Fatalf("result = %+v", res)
	}
	tcrNoWorktrees(t, repo)
}

// Срок вышел: TimedOut, процессы сняты, копия удалена.
func TestTryToolchainTimeout(t *testing.T) {
	repo := tryRepo(t)
	spec := trySpec(repo, tryTC("sleep 30"))
	spec.GateTimeout = 300 * time.Millisecond
	t0 := time.Now()
	res, err := tryEngine().TryToolchain(context.Background(), spec)
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || !res.TimedOut || res.Step != "check" {
		t.Fatalf("result = %+v", res)
	}
	if time.Since(t0) > 20*time.Second {
		t.Fatalf("took %v", time.Since(t0))
	}
	tcrNoWorktrees(t, repo)
}

// Срок без TrySpec.GateTimeout — gate_timeout_min конфигурации.
func TestTryToolchainTimeoutFromConfig(t *testing.T) {
	repo := tryRepo(t)
	spec := trySpec(repo, tryTC("sleep 1"))
	spec.GateTimeout = 0
	spec.Config = testConfig()
	spec.Config.GateTimeoutMin = 1
	res, err := tryEngine().TryToolchain(context.Background(), spec)
	if err != nil || !res.Passed {
		t.Fatalf("TryToolchain: %v, %+v", err, res)
	}
}

// Подготовка упала: проверка не запускается, шаг setup, конец вывода не длиннее 2000 байт.
func TestTryToolchainSetupFails(t *testing.T) {
	repo := tryRepo(t)
	marker := filepath.Join(t.TempDir(), "check-ran")
	tc := tryTC("touch " + marker)
	tc.Setup = "echo " + strings.Repeat("x", 5000) + "; echo THE-END; exit 7"
	res, err := tryEngine().TryToolchain(context.Background(), trySpec(repo, tc))
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || res.Step != "setup" || res.ExitCode != 7 || res.Command != tc.Setup || !strings.Contains(res.Output, "THE-END") {
		t.Fatalf("result = %.300v", res)
	}
	if len(res.Output) > setupTail {
		t.Fatalf("output is %d bytes", len(res.Output))
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("check ran after a failed setup")
	}
	tcrNoWorktrees(t, repo)
}

// Каталог зависимостей не скрыт .gitignore: шаг deps, подготовка не запускается.
func TestTryToolchainDepsNotIgnored(t *testing.T) {
	repo := tryRepo(t)
	marker := filepath.Join(t.TempDir(), "setup-ran")
	tc := tryTC("true")
	tc.Setup = "touch " + marker
	tc.Deps = []string{"lib"}
	res, err := tryEngine().TryToolchain(context.Background(), trySpec(repo, tc))
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || res.Step != "deps" || !strings.Contains(res.Output, "lib") || !strings.Contains(res.Output, ".gitignore") {
		t.Fatalf("result = %+v", res)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("setup ran with unignored dependencies")
	}
	tcrNoWorktrees(t, repo)
}

// Отмена: ошибка отмены, процессы подготовки сняты, рабочая копия удалена.
func TestTryToolchainCancelLeavesNothing(t *testing.T) {
	for _, step := range []string{"setup", "check"} {
		t.Run(step, func(t *testing.T) {
			repo := tryRepo(t)
			pids := filepath.Join(t.TempDir(), "pids")
			hang := "sleep 60 & echo $$ $! > " + pids + "; wait"
			tc := tryTC("true")
			if step == "setup" {
				tc.Setup = hang
			} else {
				tc.Check = hang
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			type out struct {
				res TryResult
				err error
			}
			done := make(chan out, 1)
			go func() {
				r, err := tryEngine().TryToolchain(ctx, trySpec(repo, tc))
				done <- out{r, err}
			}()
			var fields []string
			for i := 0; i < 200 && len(fields) != 2; i++ {
				time.Sleep(50 * time.Millisecond)
				b, _ := os.ReadFile(pids)
				fields = strings.Fields(string(b))
			}
			if len(fields) != 2 {
				t.Fatal("the command did not start")
			}
			cancel()
			var o out
			select {
			case o = <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("TryToolchain did not return after cancel")
			}
			if !errors.Is(o.err, context.Canceled) {
				t.Fatalf("err = %v, result %+v", o.err, o.res)
			}
			for _, f := range fields {
				pid, _ := strconv.Atoi(f)
				gone := false
				for i := 0; i < 100 && !gone; i++ {
					gone = syscall.Kill(pid, 0) != nil
					if !gone {
						time.Sleep(50 * time.Millisecond)
					}
				}
				if !gone {
					t.Fatalf("process %d is still alive", pid)
				}
			}
			tcrNoWorktrees(t, repo)
		})
	}
}

// gate_cmd конфига важнее check предложения; конфиг вызывающего не меняется.
func TestTryToolchainGateCmdBeatsCheck(t *testing.T) {
	repo := tryRepo(t)
	cfg := testConfig()
	cfg.GateCmd = "exit 3"
	spec := trySpec(repo, tryTC("exit 0"))
	spec.Config = cfg
	res, err := tryEngine().TryToolchain(context.Background(), spec)
	if err != nil {
		t.Fatalf("TryToolchain: %v", err)
	}
	if res.Passed || res.ExitCode != 3 || res.Command != "exit 3" || res.Step != "check" {
		t.Fatalf("result = %+v", res)
	}
	if cfg.Toolchain != nil || cfg.GateCmd != "exit 3" {
		t.Fatalf("config was changed: %+v", cfg)
	}
}

// Без gate_cmd команда — check предложения, а конфиг с набором не затирается.
func TestTryToolchainKeepsCallerConfig(t *testing.T) {
	repo := tryRepo(t)
	cfg := tcrConfig(&config.ToolchainConfig{Name: "custom", Check: "exit 9", Tests: []string{"x/**"}})
	spec := trySpec(repo, tryTC("exit 0"))
	spec.Config = cfg
	res, err := tryEngine().TryToolchain(context.Background(), spec)
	if err != nil || !res.Passed {
		t.Fatalf("TryToolchain: %v, %+v", err, res)
	}
	if cfg.Toolchain == nil || cfg.Toolchain.Check != "exit 9" {
		t.Fatalf("config was changed: %+v", cfg.Toolchain)
	}
}

// Запуск через стаб песочницы: подготовка с сетью, проверка без неё.
func TestTryToolchainRunsInSandbox(t *testing.T) {
	repo := tryRepo(t)
	var rec []string
	spec := trySpec(repo, tryTC("test -f deps/lib.txt"))
	spec.Toolchain.Setup = "mkdir -p deps && echo lib > deps/lib.txt"
	spec.Sandbox = &tcrNetEnv{rec: &rec, mu: &sync.Mutex{}}
	res, err := tryEngine().TryToolchain(context.Background(), spec)
	if err != nil || !res.Passed {
		t.Fatalf("TryToolchain: %v, %+v", err, res)
	}
	if len(rec) != 2 || !strings.HasPrefix(rec[0], "net=true") || !strings.Contains(rec[0], "mkdir -p deps") ||
		!strings.HasPrefix(rec[1], "net=false") || !strings.Contains(rec[1], "test -f deps/lib.txt") {
		t.Fatalf("calls: %q", rec)
	}
}

// runtimeFailEnv — песочница, чей контейнер не запускается.
type runtimeFailEnv struct{}

func (runtimeFailEnv) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return proc.Result{ExitCode: 125}, fmt.Errorf("%w: boom", sandbox.ErrRuntime)
}
func (runtimeFailEnv) Check(context.Context) error { return nil }
func (runtimeFailEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "x"} }

// Сбой среды — ошибка пробы, а не красный итог; копия удалена.
func TestTryToolchainRuntimeFailureIsError(t *testing.T) {
	for _, withSetup := range []bool{false, true} {
		repo := tryRepo(t)
		spec := trySpec(repo, tryTC("true"))
		if withSetup {
			spec.Toolchain.Setup = "true"
		}
		spec.Sandbox = runtimeFailEnv{}
		_, err := tryEngine().TryToolchain(context.Background(), spec)
		if !errors.Is(err, sandbox.ErrRuntime) {
			t.Fatalf("setup=%v: err = %v", withSetup, err)
		}
		tcrNoWorktrees(t, repo)
	}
}

// Проба не состоялась (нет базового коммита): ошибка git.
func TestTryToolchainBadBaseRef(t *testing.T) {
	repo := tryRepo(t)
	spec := trySpec(repo, tryTC("true"))
	spec.BaseRef = "no-such-ref"
	if _, err := tryEngine().TryToolchain(context.Background(), spec); err == nil {
		t.Fatal("expected an error")
	}
}
