package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/testauthor"
)

func TestAuthorDoctorRoles(t *testing.T) {
	dcPath(t, "go", "git", "claude")
	cfg := dcCodexCfg(t, codextest.Script{Login: codextest.SignedIn}, config.Modes{Balanced: &config.ModeSettings{TestAuthor: "gpt"}})
	cfg.DefaultPaid = "claude-sonnet"
	rep := dcDoctor(cfg, false)
	if check, ok := dcCodexCheck(t, rep); !ok || !check.OK {
		t.Fatal(rep.Checks)
	}
	warned := false
	for _, c := range rep.Checks {
		if c.Name == "balanced:test_author" && c.OK && strings.Contains(c.Details, "fallback unavailable") {
			warned = true
		}
	}
	if !warned {
		t.Fatal(rep.Checks)
	}
	cfg.DefaultPaid = "gpt"
	cfg.Modes.Balanced.Orchestrator = "claude-sonnet"
	if doctorClaudeNotNeeded(cfg) {
		t.Fatal("missing fallback role")
	}
	cfg.Modes.Balanced.TestAuthor = ""
	if !doctorClaudeNotNeeded(cfg) {
		t.Fatal("orchestrator counted without test author")
	}
	if _, called := codextest.Exec(t); called {
		t.Fatal("unexpected model call")
	}
}

func TestAuthorStandFallback(t *testing.T) {
	cfg := testConfig()
	other := cfg.Profiles["basalt"]
	other.Name = "other"
	cfg.Profiles["other"] = other
	probe := uxProber()
	s := authorStep{engine: NewEngine(&taRecorder{}, probe), spec: RunSpec{Config: cfg, mode: config.Mode{Local: "basalt", Orchestrator: "other"}}}
	if p, why := s.fallback(context.Background()); why != "" || p.Model != probe.res.ModelID {
		t.Fatal(p, why)
	}
	probe.err = errors.New("offline")
	if _, why := s.fallback(context.Background()); !strings.Contains(why, "offline") {
		t.Fatal(why)
	}
	other.Kind = config.KindAPI
	cfg.Profiles["other"] = other
	if _, why := s.fallback(context.Background()); !strings.Contains(why, "API") {
		t.Fatal(why)
	}
}

func TestAuthorUnstartedAndStarted(t *testing.T) {
	for _, started := range []bool{false, true} {
		dir := initDemoRepo(t)
		spec := taSpec(dir, "start", SliderBalanced)
		spec.GateCmd = "true"
		spec.Config.Modes.Balanced = &config.ModeSettings{TestAuthor: "claude-sonnet", Orchestrator: "basalt"}
		if !started {
			p := spec.Config.Profiles["claude-sonnet"]
			p.Program = filepath.Join(dir, "missing")
			spec.Config.Profiles[p.Name] = p
		}
		rec := &taRecorder{ta: func(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
			// Сбой чтения индекса после начала платного вызова.
			if err := os.Rename(q.WorkDir, q.WorkDir+"-moved"); err != nil {
				t.Error(err)
			}
			return executor.ExecResult{InputTokens: 8}, nil
		}}
		n := 0
		spec.OnEvent = func(e Event) {
			if e.Kind == EventStageStart && e.Stage == StageTestAuthor {
				n++
			}
		}
		rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
		if rep == nil || rep.Status != StatusNeedsHuman || len(rep.TestAuthor.Attempts) != 0 || n != rep.PaidCalls || n != len(taCalls(rec)) {
			t.Fatal(rep, err, n)
		}
		if started && (n != 1 || err == nil) || !started && (n != 0 || err != nil || !strings.Contains(rep.Error, "unavailable")) {
			t.Fatal(rep.Error, err, n)
		}
	}
}

func TestSelectAfterCorrection(t *testing.T) {
	t.Setenv("GOFLAGS", "-trimpath=false")
	dir := initDemoRepo(t)
	spec := taSpec(dir, "select-corrected", SliderBalanced)
	spec.N = 1
	spec.GateCmd = "go vet ./... && go test -count=1 ./..."
	rec := &taRecorder{
		judge: func(executor.ExecRequest) executor.ExecResult { return rateLimited(rateLimitText) },
		cand: func(q executor.ExecRequest) {
			if err := os.WriteFile(filepath.Join(q.WorkDir, "calc.go"), []byte("package demo\nfunc Start()bool{return true}\nfunc Add(a,b int)int{return a+b}\n"), 0644); err != nil {
				t.Error(err)
			}
		},
		ta: func(ctx context.Context, q executor.ExecRequest) (executor.ExecResult, error) {
			code := broken28
			if q.UsageOwner == "test-author-2" {
				code = strings.Replace(code, "%q", "%+v", 1)
			}
			return executor.ExecResult{}, os.WriteFile(filepath.Join(q.WorkDir, "run_test.go"), []byte(code), 0644)
		}}
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusJudgeUnavailable || !rep.TestAuthor.Rechecked {
		t.Fatal(rep, err)
	}
	sel, err := NewEngine(&taRecorder{}, uxProber()).SelectTask(context.Background(), SelectSpec{RepoRoot: dir, TaskID: spec.TaskID, Config: spec.Config})
	if err != nil || sel.Branch == "" || !strings.Contains(mustGit(t, dir, "show", sel.Branch+":run_test.go"), "%+v") {
		t.Fatal(sel, err)
	}
}

func TestRejectedFixHasNoGateArtifact(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "test_author2.gate.log")
	if err := os.WriteFile(log, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	rep := &RunReport{RunDir: dir, TestAuthor: &TestAuthorReport{Attempts: []testauthor.Attempt{{Attempt: 1}, {Attempt: 2, Fix: true, Failure: "removed a check", Patch: "full"}}}}
	if err := saveArtifacts(rep); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("unexpected log before gate: %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "test_author2.patch")); got != "full" {
		t.Fatal(got)
	}
}
