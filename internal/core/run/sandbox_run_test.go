package run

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

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox: среда исполнения в прогоне (design §6, §10).

// rsbxGateCmd на машине пользователя всегда красная: зелёный гейт возможен
// только через среду, которая отвечает по содержимому рабочей копии.
const rsbxGateCmd = "exit 7"

type rsbxCall struct {
	dir  string
	name string
	args []string
}

type rsbxEnv struct {
	mu       sync.Mutex
	calls    []rsbxCall
	checks   int
	checkErr error
}

// Run отвечает вместо контейнера: гейт зелёный, если calc.go в рабочей копии исправлен.
func (e *rsbxEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.calls = append(e.calls, rsbxCall{dir: dir, name: name, args: slices.Clone(args)})
	e.mu.Unlock()
	data, _ := os.ReadFile(filepath.Join(dir, "calc.go"))
	if strings.Contains(string(data), "a + b") {
		return proc.Result{Stdout: []byte("ok из песочницы\n")}, nil
	}
	return proc.Result{ExitCode: 1, Stdout: []byte("FAIL из песочницы\n")}, errors.New("exit status 1")
}

func (e *rsbxEnv) Check(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.checks++
	return e.checkErr
}

func (e *rsbxEnv) Info() sandbox.Info { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func (e *rsbxEnv) snapshot() []rsbxCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.calls)
}

type rsbxRecExec struct {
	inner executor.Executor
	mu    sync.Mutex
	reqs  []executor.ExecRequest
}

func (r *rsbxRecExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	return r.inner.Run(ctx, req)
}

func rsbxSpec(repoDir, id string, env sandbox.Env) RunSpec {
	spec := uxSpec(repoDir, id)
	spec.GateCmd = rsbxGateCmd
	spec.Sandbox = env
	return spec
}

// rsbxProbeExec — исполнитель с автором зондов: пишет один новый файл зонда.
func rsbxProbeExec(t *testing.T) *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isProbeCall(req) {
			probe := "package demo\n\nimport \"testing\"\n\nfunc TestProbeZero(t *testing.T) {\n\tif Add(0, 0) != 0 {\n\t\tt.Fatal(\"zero\")\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(req.WorkDir, "fibe_probe_01_test.go"), []byte(probe), 0o644); err != nil {
				t.Errorf("запись зонда: %v", err)
			}
			return executor.ExecResult{ExitCode: 0}, nil
		}
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
}

func TestSandboxAllGatesGoThroughEnv(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	env := &rsbxEnv{}
	spec := rsbxSpec(repoDir, "sbx-gates", env)
	spec.ForceProbes = true
	rep, err := NewEngine(rsbxProbeExec(t), uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s: %s", rep.Status, rep.Error)
	}
	green := 0
	for _, c := range rep.Candidates {
		if c.GatePassed {
			green++
			if !strings.Contains(c.GateOutput, "из песочницы") {
				t.Errorf("гейт кандидата c%d прошёл не через среду: %q", c.Index, c.GateOutput)
			}
		}
	}
	if green != 2 {
		t.Fatalf("оба кандидата должны позеленеть через среду (на машине гейт всегда красный): %d", green)
	}
	if rep.Probes == nil {
		t.Fatalf("матрица зондов отсутствует: %s", rep.ProbesUnavailable)
	}

	gates, cells := 0, 0
	dirs := map[string]bool{}
	for _, c := range env.snapshot() {
		if c.name != "sh" || len(c.args) != 2 || c.args[0] != "-c" {
			t.Fatalf("через среду должна идти команда sh -c: %+v", c)
		}
		if c.args[1] == rsbxGateCmd {
			gates++
			dirs[c.dir] = true
		} else {
			cells++
		}
	}
	// Предполётный гейт и два гейта кандидатов — в трёх разных рабочих копиях.
	if gates < 3 || len(dirs) < 3 {
		t.Fatalf("гейтов через среду %d в %d рабочих копиях, нужно не меньше 3 и 3", gates, len(dirs))
	}
	// Один зонд на двух зелёных кандидатах.
	if cells < 2 {
		t.Fatalf("ячеек зондов через среду %d, нужно не меньше 2", cells)
	}
	if env.checks != 1 {
		t.Fatalf("проверка среды должна пройти один раз, прошла %d", env.checks)
	}
}

// rsbxBrokenCellsEnv — среда, в которой гейты работают, а контейнер ячейки зонда
// не запускается (код 125 рантайма).
type rsbxBrokenCellsEnv struct{ rsbxEnv }

func (e *rsbxBrokenCellsEnv) Run(ctx context.Context, dir, name string, args ...string) (proc.Result, error) {
	if len(args) == 2 && args[1] != rsbxGateCmd {
		return proc.Result{ExitCode: 125, Stderr: []byte("no such image\n")}, fmt.Errorf("%w: no such image", sandbox.ErrRuntime)
	}
	return e.rsbxEnv.Run(ctx, dir, name, args...)
}

func TestSandboxRuntimeFailureInProbeCellIsNotCompileError(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	env := &rsbxBrokenCellsEnv{}
	spec := rsbxSpec(repoDir, "sbx-cell", env)
	spec.ForceProbes = true
	rep, err := NewEngine(rsbxProbeExec(t), uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	// Сбой рантайма — отказ шага зондов, а не «зонд не компилируется»: иначе
	// зонд молча ушёл бы в skipped_files, будто он плох сам по себе.
	if rep.Probes != nil {
		t.Fatalf("матрица зондов построена при сбое рантайма: %+v", rep.Probes)
	}
	if !strings.Contains(rep.ProbesUnavailable, "no such image") {
		t.Fatalf("probes_unavailable должен нести текст рантайма: %q", rep.ProbesUnavailable)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("прогон продолжается выбором без зондов: статус %s (%s)", rep.Status, rep.Error)
	}
}

func TestSandboxCheckFailsBeforeStandAndExecutor(t *testing.T) {
	repoDir := initDemoRepo(t)
	env := &rsbxEnv{checkErr: errors.New("образ golang:1.27 не найден: выполните docker pull golang:1.27")}
	rec := &rsbxRecExec{inner: winnerExec()}
	prober := &benchOvCountProber{res: uxProber().res}
	rep, err := NewEngine(rec, prober).RunTask(context.Background(), rsbxSpec(repoDir, "sbx-check", env))
	if err == nil {
		t.Fatalf("отказ проверки песочницы должен завершать прогон ошибкой: %+v", rep)
	}
	for _, want := range []string{"golang:1.27", "docker pull golang:1.27"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("в ошибке нет %q: %v", want, err)
		}
	}
	if prober.calls != 0 {
		t.Errorf("стенд опрошен до проверки песочницы: %d", prober.calls)
	}
	if len(rec.reqs) != 0 {
		t.Errorf("исполнитель вызван при отказе песочницы: %d", len(rec.reqs))
	}
	if len(env.snapshot()) != 0 {
		t.Errorf("гейт запущен при отказе песочницы: %+v", env.snapshot())
	}
	if _, statErr := os.Stat(filepath.Join(repoDir, ".fibe", "wt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("рабочие копии созданы при отказе песочницы (stat: %v)", statErr)
	}
}

func TestSandboxEveryRequestCarriesEnv(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	env := &rsbxEnv{}
	rec := &rsbxRecExec{inner: winnerExec()}
	if _, err := NewEngine(rec, uxProber()).RunTask(context.Background(), rsbxSpec(repoDir, "sbx-req", env)); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(rec.reqs) < 3 {
		t.Fatalf("ожидались запросы кандидатов и судьи: %d", len(rec.reqs))
	}
	readonly := 0
	for _, req := range rec.reqs {
		if req.Sandbox != sandbox.Env(env) {
			t.Errorf("запрос режима %s без среды песочницы", req.Mode)
		}
		if req.Mode == executor.ModeReadOnly {
			readonly++
		}
	}
	if readonly == 0 {
		t.Fatal("в прогоне не было запроса только на чтение — тест ничего не доказал")
	}
}

func rsbxSandboxKey(t *testing.T, runDir string) (map[string]any, bool) {
	t.Helper()
	v, ok := readReportMap(t, runDir)["sandbox"]
	if !ok {
		return nil, false
	}
	m, isMap := v.(map[string]any)
	if !isMap {
		t.Fatalf("sandbox в report.json — не объект: %T", v)
	}
	return m, true
}

func TestSandboxReportKey(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), rsbxSpec(repoDir, "sbx-rep", &rsbxEnv{}))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Sandbox == nil || *rep.Sandbox != (sandbox.Info{Runtime: "docker", Image: "golang:1.27"}) {
		t.Fatalf("RunReport.Sandbox: %+v", rep.Sandbox)
	}
	m, ok := rsbxSandboxKey(t, rep.RunDir)
	if !ok || m["runtime"] != "docker" || m["image"] != "golang:1.27" {
		t.Fatalf("report.json sandbox: %v (есть=%v)", m, ok)
	}
}

func TestNoSandboxNoReportKey(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rep, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), uxSpec(repoDir, "sbx-none"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Sandbox != nil {
		t.Fatalf("RunReport.Sandbox без песочницы: %+v", rep.Sandbox)
	}
	if _, ok := rsbxSandboxKey(t, rep.RunDir); ok {
		t.Fatal("report.json содержит sandbox без песочницы")
	}
}

func TestSandboxKeySurvivesSelect(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	prev, err := NewEngine(judgeUnavailableExec(), uxProber()).RunTask(context.Background(), rsbxSpec(repoDir, "sbx-sel", &rsbxEnv{}))
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if prev.Status != StatusJudgeUnavailable {
		t.Fatalf("подготовительный RunTask: статус %s", prev.Status)
	}
	rep, err := NewEngine(&selectExec{answer: winnerB}, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "sbx-sel"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("SelectTask: статус %s", rep.Status)
	}
	m, ok := rsbxSandboxKey(t, rep.RunDir)
	if !ok || m["runtime"] != "docker" || m["image"] != "golang:1.27" {
		t.Fatalf("fibe select потерял sandbox в report.json: %v (есть=%v)", m, ok)
	}
}

func TestSandboxDoTaskChecksBeforePlanner(t *testing.T) {
	repoDir := plRepo(t)
	ex := &plExec{answers: answers(plAnswer(plPlan()))}
	env := &rsbxEnv{checkErr: errors.New("образ golang:1.27 не найден: выполните docker pull golang:1.27")}
	spec := plDoSpec(repoDir, "sbx-do")
	spec.Sandbox = env
	_, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err == nil || !strings.Contains(err.Error(), "golang:1.27") {
		t.Fatalf("отказ песочницы должен завершать fibe do ошибкой с именем образа: %v", err)
	}
	if len(ex.planReqs) != 0 {
		t.Fatalf("планировщик вызван до проверки песочницы: %d", len(ex.planReqs))
	}
	plAssertNoFile(t, plFile(repoDir, "sbx-do"))
}

func rsbxCheck(rep *DoctorReport, name string) (DoctorCheck, bool) {
	for _, c := range rep.Checks {
		if c.Name == name {
			return c, true
		}
	}
	return DoctorCheck{}, false
}

func TestDoctorSandboxReady(t *testing.T) {
	// Гейт doctor в песочнице идёт во временной рабочей копии HEAD, а не в корне
	// репозитория (design §10): каталог команды можно увести в карантин.
	repoDir := initDemoRepo(t)
	env := &rsbxEnv{}
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    repoDir,
		Config:      testConfig(),
		GateCmd:     rsbxGateCmd,
		GateTimeout: time.Minute,
		Sandbox:     env,
	})
	sb, ok := rsbxCheck(rep, "sandbox")
	if !ok || !sb.OK || !strings.Contains(sb.Details, "docker") || !strings.Contains(sb.Details, "golang:1.27") {
		t.Fatalf("проверка sandbox: %+v (есть=%v)", sb, ok)
	}
	g, ok := rsbxCheck(rep, "gate")
	if !ok || !g.OK || !strings.Contains(g.Details, "runs (passed=") {
		t.Fatalf("гейт doctor должен пройти через среду: %+v (есть=%v)", g, ok)
	}
	calls := env.snapshot()
	if len(calls) != 1 || !slices.Equal(calls[0].args, []string{"-c", rsbxGateCmd}) {
		t.Fatalf("вызовы среды: %+v", calls)
	}
	real, err := filepath.EvalSymlinks(repoDir)
	if err != nil {
		t.Fatal(err)
	}
	if calls[0].dir == repoDir || calls[0].dir == real {
		t.Fatalf("гейт doctor --sandbox запущен в корне репозитория, а не во временной рабочей копии: %s", calls[0].dir)
	}
	if _, statErr := os.Stat(calls[0].dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("временная рабочая копия doctor не удалена: %s (stat: %v)", calls[0].dir, statErr)
	}
}

func TestDoctorSandboxMissingImage(t *testing.T) {
	env := &rsbxEnv{checkErr: errors.New("образ golang:1.27 не найден: выполните docker pull golang:1.27")}
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    t.TempDir(),
		Config:      testConfig(),
		GateCmd:     rsbxGateCmd,
		GateTimeout: time.Minute,
		Sandbox:     env,
	})
	sb, ok := rsbxCheck(rep, "sandbox")
	if !ok || sb.OK || !strings.Contains(sb.Details, "docker pull golang:1.27") {
		t.Fatalf("проверка sandbox: %+v (есть=%v)", sb, ok)
	}
	if rep.OK {
		t.Fatal("отчёт doctor должен быть неуспешным")
	}
	if _, ok := rsbxCheck(rep, "gate"); ok {
		t.Fatal("гейт не должен запускаться при отказе песочницы")
	}
	if len(env.snapshot()) != 0 {
		t.Fatalf("среда вызвана при отказе проверки: %+v", env.snapshot())
	}
}

func TestDoctorWithoutSandboxHasNoCheck(t *testing.T) {
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    t.TempDir(),
		Config:      testConfig(),
		GateCmd:     "true",
		GateTimeout: time.Minute,
	})
	if _, ok := rsbxCheck(rep, "sandbox"); ok {
		t.Fatal("без песочницы проверки sandbox быть не должно")
	}
	if g, ok := rsbxCheck(rep, "gate"); !ok || !g.OK {
		t.Fatalf("гейт без песочницы: %+v (есть=%v)", g, ok)
	}
}
