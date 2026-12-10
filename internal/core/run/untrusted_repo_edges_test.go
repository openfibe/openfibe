package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gate"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// Замороженные тесты change'а untrusted-repo-edges.

func urGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func urSpec(repoDir, id string) RunSpec {
	return RunSpec{
		TaskID: id, RepoRoot: repoDir, TaskPrompt: "Почини Add", GateCmd: "go test -count=1 ./...",
		GateMode: gate.ModeRedGreen, FrozenTests: []string{"calc_test.go"}, Slider: SliderBalanced, N: 2,
		GateTimeout: 30 * time.Second, Config: testConfig(), IsolatedSnapshot: true,
	}
}

// urFilterRun — прогон в снимке, где кандидаты с номером вызова из touches меняют
// файл под фильтром. Возвращает отчёт и число платных вызовов.
func urFilterRun(t *testing.T, id string, touches func(call int32) bool) (*RunReport, int32) {
	t.Helper()
	repoDir := initDemoRepo(t)
	urGit(t, repoDir, "config", "filter.up.clean", "cat")
	for name, body := range map[string]string{".gitattributes": "*.dat filter=up\n", "a.dat": "one\n"} {
		if err := os.WriteFile(filepath.Join(repoDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	urGit(t, repoDir, "add", ".gitattributes", "a.dat")
	urGit(t, repoDir, "commit", "-qm", "filter")
	var paid, local int32
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paid, 1)
			return executor.ExecResult{}, nil
		}
		if touches(atomic.AddInt32(&local, 1)) {
			if err := os.WriteFile(filepath.Join(req.WorkDir, "a.dat"), []byte("two\n"), 0o644); err != nil {
				return executor.ExecResult{}, err
			}
		}
		return executor.ExecResult{}, nil
	}}
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}
	rep, err := NewEngine(ex, prober).RunTask(context.Background(), urSpec(repoDir, id))
	if err != nil {
		t.Fatal(err)
	}
	return rep, atomic.LoadInt32(&paid)
}

// Сценарий «Все отвергнуты из-за фильтра git».
func TestNoEscalationWhenAllRefusedByFilter(t *testing.T) {
	rep, paid := urFilterRun(t, "ur-all", func(int32) bool { return true })
	if rep.Status != StatusNeedsHuman || rep.Escalated || rep.PaidCalls != 0 || paid != 0 {
		t.Errorf("платный вызов впустую: status=%s escalated=%v paid=%d вызовов=%d", rep.Status, rep.Escalated, rep.PaidCalls, paid)
	}
	m := readReportMap(t, rep.RunDir)
	if why, _ := m["escalation_skipped"].(string); !strings.Contains(why, "filter") {
		t.Errorf("escalation_skipped: %q", why)
	}
}

// Сценарий «Из-за фильтра отвергнуты не все»: дифф не снят по другой причине.
func TestEscalationWhenDiffFailedForOtherReason(t *testing.T) {
	repoDir := initDemoRepo(t)
	var paid int32
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Lane == config.LanePaid {
			atomic.AddInt32(&paid, 1)
			return executor.ExecResult{}, nil
		}
		// Вложенный репозиторий без коммитов: git add его не берёт.
		urGit(t, req.WorkDir, "init", "-q", "nested")
		return executor.ExecResult{}, nil
	}}
	prober := &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}}
	rep, err := NewEngine(ex, prober).RunTask(context.Background(), urSpec(repoDir, "ur-other"))
	if err != nil {
		t.Fatal(err)
	}
	if rep.Candidates[0].DQ != gate.DQDiffFailed {
		t.Fatalf("дифф должен был не сняться: %+v", rep.Candidates[0])
	}
	if !rep.Escalated || atomic.LoadInt32(&paid) != 1 || rep.EscalationSkipped != "" {
		t.Errorf("эскалация должна быть: escalated=%v, вызовов=%d, %q", rep.Escalated, paid, rep.EscalationSkipped)
	}
}

// Сценарий «Из-за фильтра отвергнуты не все»: роя двое, третий вызов — дожим.
func TestEscalationWhenNotAllRefusedByFilter(t *testing.T) {
	for name, touches := range map[string]func(int32) bool{
		"один из роя": func(n int32) bool { return n != 1 },
		"дожим":       func(n int32) bool { return n <= 2 },
	} {
		t.Run(name, func(t *testing.T) {
			rep, paid := urFilterRun(t, "ur-some", touches)
			if !rep.Escalated || paid != 1 {
				t.Errorf("эскалация должна быть: escalated=%v вызовов=%d", rep.Escalated, paid)
			}
			if _, ok := readReportMap(t, rep.RunDir)["escalation_skipped"]; ok {
				t.Error("в отчёте лишнее поле escalation_skipped")
			}
		})
	}
}

// Сценарий «fibe run и fibe select»: по ссылке из коммита ничего не пишется.
func TestRunAndSelectRefuseTrackedRunsLink(t *testing.T) {
	repoDir := initDemoRepo(t)
	outside := t.TempDir()
	report := filepath.Join(outside, "ur-link", "report.json")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"task_id":"ur-link","status":"JUDGE_UNAVAILABLE"}`
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(repoDir, ".fibe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repoDir, ".fibe", "runs")); err != nil {
		t.Fatal(err)
	}
	urGit(t, repoDir, "add", "-f", ".fibe/runs")
	urGit(t, repoDir, "commit", "-qm", "ln")
	ex := &stubExecutor{fn: func(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
		t.Error("исполнитель не должен запускаться")
		return executor.ExecResult{}, nil
	}}
	eng := NewEngine(ex, &stubProber{res: &stand.ProbeResult{ModelID: "qwen/qwen4-35b-a3b", Family: "qwen", OptimalJobs: 2, Known: true}})
	_, runErr := eng.RunTask(context.Background(), urSpec(repoDir, "ur-link"))
	_, selErr := eng.SelectTask(context.Background(), SelectSpec{RepoRoot: repoDir, TaskID: "ur-link", Config: testConfig()})
	for name, err := range map[string]error{"run": runErr, "select": selErr} {
		if err == nil || !strings.Contains(err.Error(), "symbolic link .fibe/runs") {
			t.Errorf("%s: ожидали отказ с именем ссылки, получили %v", name, err)
		}
	}
	entries, err := os.ReadDir(filepath.Dir(report))
	if got, rErr := os.ReadFile(report); err != nil || rErr != nil || len(entries) != 1 || string(got) != body {
		t.Errorf("чужой каталог изменён: %v, %q", entries, got)
	}
}
