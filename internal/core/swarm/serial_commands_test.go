package swarm

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// serial-commands 1.2: в очередь встают команды, а код кандидаты пишут одновременно.

type scEvents struct {
	mu  sync.Mutex
	all []string
}

func (e *scEvents) add(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.all = append(e.all, fmt.Sprintf(format, args...))
}

func (e *scEvents) list() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.all)
}

func (e *scEvents) index(ev string) int { return slices.Index(e.list(), ev) }

// wait ждёт событие; false — не дождались.
func (e *scEvents) wait(ev string) bool {
	for range 1000 {
		if e.index(ev) >= 0 {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

const scFix = "package demo\n\nfunc Add(a, b int) int { return a + b }\n"

func scWrite(req executor.ExecRequest) error {
	return os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte(scFix), 0o644)
}

// scOpts — рой native с serial; гейт ждёт файл open и пишет свои начало и конец в gates.
func scOpts(t *testing.T, ev *scEvents, n int) (opts BestOfNOptions, runner func(AgentExecutor) *Runner, open, gates string) {
	t.Helper()
	repo, baseSHA, manifest := initSwarmRepo(t)
	dir := t.TempDir()
	open, gates = filepath.Join(dir, "open"), filepath.Join(dir, "gates")
	return BestOfNOptions{
		TaskID: "serial-cmd", TaskPrompt: "fix Add", FrozenBase: baseSHA, Manifest: manifest, GateMode: gate.ModeRegression,
		GateCmd:      "echo start >> " + gates + "; while [ ! -f " + open + " ]; do sleep 0.02; done; echo end >> " + gates,
		GateTimeout:  30 * time.Second,
		LocalProfile: config.Profile{Name: "basalt", Family: "qwen", Lane: config.LaneFree, Model: "qwen4", Executor: config.ExecutorNative},
		N:            n, OptimalJobs: 3,
		Toolchain:        &toolchain.Toolchain{Name: "custom", Serial: true},
		OnCandidateStart: func(i int, _ Lens, _ config.Profile) { ev.add("start %d", i) },
		OnCandidateGate: func(i int, _ Lens, waiting bool) {
			if waiting {
				ev.add("waiting %d", i)
			} else {
				ev.add("gate %d", i)
			}
		},
		OnCandidateDone: func(c CandidateResult) { ev.add("done %d %s", c.Index, c.DQ) },
	}, func(ex AgentExecutor) *Runner { return NewRunner(repo, ex) }, open, gates
}

// scIndex — номер кандидата по ракурсу в инструкции.
func scIndex(req executor.ExecRequest) int {
	for i, l := range LensesFor(3) {
		if strings.HasPrefix(req.SystemAppend, LensInstruction(l)) {
			return i + 1
		}
	}
	return 0
}

func scRelease(t *testing.T, open string) {
	if err := os.WriteFile(open, nil, 0o644); err != nil {
		t.Error(err)
	}
}

// Сценарии «Проверка занимает общий Docker», «Код пишется одновременно», «Набор с
// очередью команд», «Команда кандидата ждёт гейт другого».
func TestSerialCommandsOnlyCommandsQueue(t *testing.T) {
	ev := &scEvents{}
	opts, runner, open, gates := scOpts(t, ev, 3)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		i := scIndex(req)
		if i > 1 { // пишут код, пока идёт гейт первого
			if !ev.wait("gate 1") {
				t.Error("гейт первого не начался")
			}
			ev.add("code %d", i)
		}
		if i == 2 { // команда набора в терминале второго
			release, err := req.Queue.Acquire(ctx, func() { ev.add("command waits") })
			if err != nil {
				return executor.ExecResult{}, err
			}
			ev.add("command")
			release()
		}
		return executor.ExecResult{}, scWrite(req)
	}}
	go func() { // гейт первого отпускается, когда второй и третий встали за ним
		if !ev.wait("command waits") || !ev.wait("waiting 3") || ev.index("command") >= 0 || ev.index("done 1 ") >= 0 {
			t.Errorf("пока идёт гейт первого: %v", ev.list())
		}
		scRelease(t, open)
	}()
	if _, err := runner(ex).RunBestOfN(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(gates)
	if got := strings.Join(strings.Fields(string(data)), " "); got != "start end start end start end" {
		t.Errorf("гейты пересеклись: %s", got)
	}
	for i := 1; i <= 3; i++ {
		if ev.index(fmt.Sprintf("start %d", i)) > ev.index("gate 1") {
			t.Errorf("кандидат %d начал после гейта: %v", i, ev.list())
		}
	}
	// Сценарий cli-run «Гейт ждёт»: ожидание, итог первого, начало гейта.
	if w, d, g := ev.index("waiting 3"), ev.index("done 1 "), ev.index("gate 3"); w > d || d > g || ev.index("waiting 1") >= 0 {
		t.Errorf("ожидание и начало гейта: %v", ev.list())
	}
}

// Сценарий «Дисквалификация без очереди».
func TestSerialCommandsTamperedDoesNotWait(t *testing.T) {
	ev := &scEvents{}
	opts, runner, open, _ := scOpts(t, ev, 2)
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if scIndex(req) == 2 {
			ev.wait("gate 1")
			return executor.ExecResult{}, os.WriteFile(filepath.Join(req.WorkDir, "calc_test.go"), []byte("package demo\n"), 0o644)
		}
		return executor.ExecResult{}, scWrite(req)
	}}
	go func() {
		if !ev.wait("done 2 "+string(gate.DQTestTampered)) || ev.index("done 1 ") >= 0 {
			t.Errorf("дисквалификация ждала гейт: %v", ev.list())
		}
		scRelease(t, open)
	}()
	if _, err := runner(ex).RunBestOfN(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if ev.index("gate 2") >= 0 || ev.index("waiting 2") >= 0 {
		t.Errorf("события: %v", ev.list())
	}
}

// Сценарий «Платный кандидат»: cli держит очередь от старта до конца гейта, остальные пишут код.
func TestSerialCommandsCLIHoldsQueue(t *testing.T) {
	ev := &scEvents{}
	opts, runner, open, _ := scOpts(t, ev, 1)
	opts.ExtraPaidProfile = &config.Profile{Name: "claude-sonnet", Family: "claude", Lane: config.LanePaid, Model: "sonnet"}
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			if req.Queue != nil {
				t.Error("cli получил очередь, которую сам держит")
			}
			if !ev.wait("waiting 1") { // локальный написал код и ждёт
				t.Errorf("локальный не дошёл до очереди: %v", ev.list())
			}
			return executor.ExecResult{}, scWrite(req)
		}
		ev.wait("start 2")
		return executor.ExecResult{}, scWrite(req)
	}}
	scRelease(t, open)
	if _, err := runner(ex).RunBestOfN(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if ev.index("gate 1") < ev.index("done 2 ") || ev.index("waiting 2") >= 0 {
		t.Errorf("гейт локального начался при работающем cli: %v", ev.list())
	}
}

// Платный codex берёт очередь на каждую команду сам (codex-subscription): всю работу
// он её не держит, и гейт локального его не ждёт.
func TestSerialCommandsCodexSharesQueue(t *testing.T) {
	ev := &scEvents{}
	opts, runner, open, _ := scOpts(t, ev, 1)
	opts.ExtraPaidProfile = &config.Profile{Name: "gpt", Kind: config.KindCodexSub, Family: "gpt", Lane: config.LanePaid}
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane != config.LanePaid {
			ev.wait("start 2")
			return executor.ExecResult{}, scWrite(req)
		}
		if req.Queue == nil {
			t.Error("codex не получил очередь команд")
		}
		if !ev.wait("gate 1") {
			t.Errorf("гейт локального ждёт codex: %v", ev.list())
		}
		return executor.ExecResult{}, scWrite(req)
	}}
	scRelease(t, open)
	if _, err := runner(ex).RunBestOfN(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
}

// Сценарий «Отмена в очереди».
func TestSerialCommandsCancelWhileWaiting(t *testing.T) {
	ev := &scEvents{}
	opts, runner, _, gates := scOpts(t, ev, 2)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if scIndex(req) == 2 {
			ev.wait("gate 1")
		}
		return executor.ExecResult{}, scWrite(req)
	}}
	go func() {
		ev.wait("waiting 2")
		cancel()
	}()
	if _, err := runner(ex).RunBestOfN(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка %v", err)
	}
	if data, _ := os.ReadFile(gates); strings.Count(string(data), "start") != 1 || ev.index("gate 2") >= 0 {
		t.Errorf("гейт после отмены: %q, %v", data, ev.list())
	}
}

// Без serial ожиданий нет, а начало гейта сообщается о каждом; repair о гейте не сообщает.
func TestCandidateGateWithoutSerial(t *testing.T) {
	ev := &scEvents{}
	opts, runner, open, _ := scOpts(t, ev, 2)
	opts.Toolchain = &toolchain.Toolchain{Name: "custom"}
	scRelease(t, open)
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Queue != nil {
			t.Error("очередь без serial")
		}
		return executor.ExecResult{}, scWrite(req)
	}}
	r := runner(ex)
	if _, err := r.RunBestOfN(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if ev.index("gate 1") < 0 || ev.index("gate 2") < 0 || strings.Contains(strings.Join(ev.list(), ","), "waiting") {
		t.Errorf("события: %v", ev.list())
	}
	before := len(ev.list())
	if _, err := r.RunRepair(context.Background(), RepairOptions{Base: opts}); err != nil {
		t.Fatal(err)
	}
	if len(ev.list()) != before {
		t.Errorf("repair сообщил о гейте: %v", ev.list()[before:])
	}
}
