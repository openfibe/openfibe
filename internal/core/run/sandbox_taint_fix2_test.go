package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-sandbox, правки по ревью 334a16e: заражение рабочей копии (design §13)
// и гейт doctor во временной рабочей копии (design §10).

// rtaintEnv — гейт как у rsbxEnv, но в рабочей копии с суффиксом taintSuffix
// (пусто — в любой) возвращает ошибку заражения.
type rtaintEnv struct {
	mu          sync.Mutex
	taintSuffix string
	always      bool
	dirs        []string
}

func (e *rtaintEnv) Run(_ context.Context, dir, name string, args ...string) (proc.Result, error) {
	e.mu.Lock()
	e.dirs = append(e.dirs, dir)
	e.mu.Unlock()
	if e.always || (e.taintSuffix != "" && strings.HasSuffix(dir, e.taintSuffix)) {
		return proc.Result{ExitCode: 1, Stdout: []byte("FAIL\n")},
			errors.Join(errors.New("exit status 1"), fmt.Errorf("%w: sub/.git", sandbox.ErrTainted))
	}
	data, _ := os.ReadFile(filepath.Join(dir, "calc.go"))
	if strings.Contains(string(data), "a + b") {
		return proc.Result{Stdout: []byte("ok из песочницы\n")}, nil
	}
	return proc.Result{ExitCode: 1, Stdout: []byte("FAIL из песочницы\n")}, errors.New("exit status 1")
}

func (e *rtaintEnv) Check(context.Context) error { return nil }
func (e *rtaintEnv) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "golang:1.27"} }

func TestRunTaintedCandidateIsDisqualifiedRunContinues(t *testing.T) {
	repoDir := initDemoRepo(t)
	env := &rtaintEnv{taintSuffix: "-c1"}
	spec := rsbxSpec(repoDir, "sbx-taint", env)
	// После дисквалификации c1 остаётся одна группа — судья выбирает её метку A.
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "A"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("заражение одного кандидата не должно завершать прогон ошибкой: %v", err)
	}
	var c1, c2 bool
	for _, c := range rep.Candidates {
		switch c.Index {
		case 1:
			c1 = c.DQ == gate.DQSandboxTainted && !c.GatePassed
		case 2:
			c2 = c.DQ == "" && c.GatePassed
		}
	}
	if !c1 || !c2 {
		t.Fatalf("нужны c1=DQ_SANDBOX_TAINTED и зелёный c2: %+v", rep.Candidates)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("прогон должен дойти до результата с оставшимся кандидатом: %s", rep.Status)
	}
}

func TestDoctorSandboxNotARepoFailsGateWithoutRunning(t *testing.T) {
	dir := t.TempDir()
	env := &rsbxEnv{}
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    dir,
		Config:      testConfig(),
		GateCmd:     rsbxGateCmd,
		GateTimeout: time.Minute,
		Sandbox:     env,
	})
	g, ok := rsbxCheck(rep, "gate")
	if !ok || g.OK || !strings.Contains(g.Details, "HEAD") {
		t.Fatalf("без репозитория проверка gate неуспешна и объясняет про HEAD: %+v (есть=%v)", g, ok)
	}
	if rep.OK {
		t.Fatal("отчёт doctor должен быть неуспешным")
	}
	if n := len(env.snapshot()); n != 0 {
		t.Fatalf("гейт запущен %d раз", n)
	}
}

func TestDoctorSandboxTaintFailsGate(t *testing.T) {
	repoDir := initDemoRepo(t)
	env := &rtaintEnv{always: true}
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    repoDir,
		Config:      testConfig(),
		GateCmd:     rsbxGateCmd,
		GateTimeout: time.Minute,
		Sandbox:     env,
	})
	g, ok := rsbxCheck(rep, "gate")
	if !ok || g.OK || !strings.Contains(g.Details, sandbox.ErrTainted.Error()) {
		t.Fatalf("заражение — неуспешная проверка gate с его текстом: %+v (есть=%v)", g, ok)
	}
	if len(env.dirs) != 1 || env.dirs[0] == repoDir {
		t.Fatalf("гейт doctor идёт во временной рабочей копии: %v", env.dirs)
	}
}

func TestDoctorWithoutSandboxStillRunsGateInRepoRoot(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "doctor-ran-here")
	rep := NewEngine(winnerExec(), uxProber()).DoctorWith(context.Background(), DoctorOptions{
		RepoRoot:    dir,
		Config:      testConfig(),
		GateCmd:     "touch doctor-ran-here",
		GateTimeout: time.Minute,
	})
	if g, ok := rsbxCheck(rep, "gate"); !ok || !g.OK {
		t.Fatalf("без песочницы гейт doctor идёт как прежде: %+v", g)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("без песочницы гейт doctor должен идти в каталоге репозитория: %v", err)
	}
}
