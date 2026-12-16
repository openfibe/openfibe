package review

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/gitx"
	"github.com/openfibe/openfibe/internal/core/stand"
)

// rvStubExec — стаб исполнителя: записывает запросы, поведение задаёт fn.
type rvStubExec struct {
	mu   sync.Mutex
	reqs []executor.ExecRequest
	fn   func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
}

func (e *rvStubExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	e.mu.Lock()
	e.reqs = append(e.reqs, req)
	e.mu.Unlock()
	return e.fn(ctx, req)
}

func (e *rvStubExec) requests() []executor.ExecRequest {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]executor.ExecRequest(nil), e.reqs...)
}

// rvStubProber — стаб опроса стенда.
type rvStubProber struct {
	mu      sync.Mutex
	calls   int
	results map[string]*stand.ProbeResult
	err     error
}

func (p *rvStubProber) Probe(ctx context.Context, profile config.Profile) (*stand.ProbeResult, error) {
	p.mu.Lock()
	p.calls++
	p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	if res, ok := p.results[profile.Name]; ok {
		return res, nil
	}
	return &stand.ProbeResult{}, nil
}

// rvInitRepo создаёт git-репозиторий с базовым коммитом; с rules == true — с AGENTS.md.
func rvInitRepo(t *testing.T, rules bool) (*gitx.Repo, string) {
	t.Helper()
	dir := t.TempDir()
	gitRun := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	gitRun("init", "-q", "-b", "main")
	gitRun("config", "user.name", "test")
	gitRun("config", "user.email", "test@local")
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rules {
		if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("# Rules\nAlways handle negative numbers.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitRun("add", "-A")
	gitRun("commit", "-qm", "base")
	repo := gitx.NewRepo(dir)
	sha, err := repo.ResolveRef(context.Background(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	return repo, sha
}

// rvProfile — профиль ревьюера для тестов.
func rvProfile(name string, kind config.Kind, family string, lane config.Lane) config.Profile {
	return config.Profile{Name: name, Kind: kind, Family: family, Lane: lane}
}

// rvOpts — опции с автором семейства claude.
func rvOpts(base string, reviewers ...config.Profile) Options {
	return Options{
		TaskID:       "t1",
		TaskPrompt:   "Fix the parser edge case.",
		FrozenBase:   base,
		Patch:        "diff --git a/a.go b/a.go\n@@ -1 +1 @@\n+return safeAdd(a, b)\n",
		AuthorFamily: "claude",
		Reviewers:    reviewers,
	}
}

// rvApprove — структурированный ответ «approve» без замечаний.
func rvApprove() executor.ExecResult {
	return executor.ExecResult{StructuredOutput: json.RawMessage(`{"verdict":"approve","summary":"ok","findings":[]}`)}
}

// Сценарий «Два ревьюера читают победителя»: допущенные идут параллельно
// (первый ждёт второго), записи — в порядке списка; поздний ответ первого
// не меняет порядок.
func TestReviewRunsParallelAndKeepsListOrder(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	release := make(chan struct{})
	entered := make(chan string, 2)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		entered <- req.Profile.Name
		select {
		case <-release:
		case <-ctx.Done():
			return executor.ExecResult{}, ctx.Err()
		}
		if req.Profile.Name == "slow" {
			time.Sleep(80 * time.Millisecond)
		}
		return executor.ExecResult{StructuredOutput: json.RawMessage(`{"verdict":"approve","summary":"` + req.Profile.Name + `","findings":[]}`)}, nil
	}}
	done := make(chan []Review)
	go func() {
		done <- Run(context.Background(), repo, exec, nil, rvOpts(base,
			rvProfile("slow", config.KindClaudeSub, "glm", config.LaneFree),
			rvProfile("fast", config.KindClaudeSub, "gemini", config.LaneFree)))
	}()
	// Параллельность: оба ревьюера должны войти в вызов до освобождения.
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("ревьюеры не пошли параллельно: второй вызов не начался")
		}
	}
	close(release)
	reviews := <-done
	if len(reviews) != 2 {
		t.Fatalf("ожидали 2 записи, получили %d", len(reviews))
	}
	if reviews[0].Profile != "slow" || reviews[0].Summary != "slow" {
		t.Errorf("запись 0 должна быть первой в списке (slow), получили %+v", reviews[0])
	}
	if reviews[1].Profile != "fast" || reviews[1].Summary != "fast" {
		t.Errorf("запись 1 должна быть второй в списке (fast), получили %+v", reviews[1])
	}
}

// Свои рабочие копии у каждого и уборка всегда, в том числе после отмены.
func TestReviewOwnWorkingCopiesAndCleansThemUp(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan string, 2)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		// Отмена после входа обоих: уборка должна сработать и на отмене.
		entered <- req.Profile.Name
		<-ctx.Done()
		return executor.ExecResult{}, ctx.Err()
	}}
	done := make(chan []Review)
	go func() {
		done <- Run(ctx, repo, exec, nil, rvOpts(base,
			rvProfile("a", config.KindClaudeSub, "glm", config.LaneFree),
			rvProfile("b", config.KindClaudeSub, "gemini", config.LaneFree)))
	}()
	<-entered
	<-entered
	cancel()
	reviews := <-done
	reqs := exec.requests()
	if len(reqs) != 2 {
		t.Fatalf("ожидали 2 вызова, получили %d", len(reqs))
	}
	if reqs[0].WorkDir == reqs[1].WorkDir {
		t.Errorf("рабочие копии должны быть разными: %s", reqs[0].WorkDir)
	}
	for i, r := range reviews {
		if r.State != StateInterrupted {
			t.Errorf("запись %d: ожидали interrupted, получили %q (%q)", i, r.State, r.Reason)
		}
	}
	for _, req := range reqs {
		if _, err := os.Lstat(req.WorkDir); !os.IsNotExist(err) {
			t.Errorf("рабочая копия %s не убрана после отмены", req.WorkDir)
		}
	}
}

// Сценарий «Победил платный кандидат»: совпадение семейств без регистра —
// skipped с причиной, называющей семейство, без вызова.
func TestReviewSkipsReviewerOfAuthorFamily(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("opus", config.KindClaudeSub, " Claude ", config.LanePaid)))
	if len(reviews) != 1 || reviews[0].State != StateSkipped {
		t.Fatalf("ожидали skipped, получили %+v", reviews)
	}
	if !strings.Contains(reviews[0].Reason, "claude") {
		t.Errorf("причина должна называть семейство claude: %q", reviews[0].Reason)
	}
	if len(exec.requests()) != 0 {
		t.Errorf("ревьюер того же семейства не должен вызываться, вызовов: %d", len(exec.requests()))
	}
}

// Сценарий «На сервере ревьюера другая модель»: сравнивается семейство активной
// модели сервера, модель в записи — с сервера.
func TestReviewStandActiveModelFamilyWins(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	prober := &rvStubProber{results: map[string]*stand.ProbeResult{
		"second": {ModelID: "qwen-coder", Family: "qwen"},
	}}
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	opts := rvOpts(base, rvProfile("second", config.KindLocalStand, "llama", config.LaneFree))
	opts.AuthorFamily = "qwen"
	reviews := Run(context.Background(), repo, exec, prober, opts)
	if len(reviews) != 1 || reviews[0].State != StateSkipped {
		t.Fatalf("ожидали skipped, получили %+v", reviews)
	}
	if !strings.Contains(reviews[0].Reason, "qwen") {
		t.Errorf("причина должна называть семейство qwen: %q", reviews[0].Reason)
	}
	if reviews[0].Model != "qwen-coder" {
		t.Errorf("модель должна быть активной моделью сервера, получили %q", reviews[0].Model)
	}
}

// Сервер не назвал семейство — сравнивается семейство профиля.
func TestReviewStandFallsBackToProfileFamily(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	prober := &rvStubProber{results: map[string]*stand.ProbeResult{
		"local1": {ModelID: "some-model"},
	}}
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	reviews := Run(context.Background(), repo, exec, prober, rvOpts(base,
		rvProfile("local1", config.KindLocalStand, "glm", config.LaneFree)))
	if len(reviews) != 1 || reviews[0].State != StateDone {
		t.Fatalf("ожидали done, получили %+v", reviews)
	}
	if reviews[0].Family != "glm" || reviews[0].Model != "some-model" {
		t.Errorf("семейство/модель: %+v", reviews[0])
	}
}

// Сценарий «Сервер ревьюера недоступен»: failed с причиной, вызова нет.
func TestReviewStandUnavailableFails(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	prober := &rvStubProber{err: errors.New("model server is unavailable")}
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	reviews := Run(context.Background(), repo, exec, prober, rvOpts(base,
		rvProfile("second", config.KindLocalStand, "llama", config.LaneFree)))
	if len(reviews) != 1 || reviews[0].State != StateFailed {
		t.Fatalf("ожидали failed, получили %+v", reviews)
	}
	if reviews[0].Family != "llama" {
		t.Errorf("семейство профиля потеряно: %+v", reviews[0])
	}
	if !strings.Contains(reviews[0].Reason, "unavailable") {
		t.Errorf("причина должна нести текст отказа сервера: %q", reviews[0].Reason)
	}
	if len(exec.requests()) != 0 {
		t.Errorf("вызов не должен состояться, вызовов: %d", len(exec.requests()))
	}
}

// Сценарий «Бюджета хватает на одного»: бюджет проверяется по порядку конфига,
// второму не хватает — skipped с причиной о бюджете.
func TestReviewPaidBudgetConsumedInListOrder(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	spends := 0
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	opts := rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LanePaid),
		rvProfile("gemini", config.KindClaudeSub, "gemini", config.LanePaid))
	opts.Spend = func() bool {
		spends++
		return spends == 1
	}
	reviews := Run(context.Background(), repo, exec, nil, opts)
	if spends != 2 {
		t.Errorf("ожидали 2 проверки бюджета, получили %d", spends)
	}
	if len(reviews) != 2 {
		t.Fatalf("ожидали 2 записи, получили %d", len(reviews))
	}
	if reviews[0].State != StateDone {
		t.Errorf("glm должен быть вызван, получили %+v", reviews[0])
	}
	if reviews[1].State != StateSkipped || !strings.Contains(reviews[1].Reason, "paid call budget") {
		t.Errorf("gemini должен быть пропущен с причиной о бюджете, получили %+v", reviews[1])
	}
}

// Сценарий «Бесплатный ревьюер при исчерпанном бюджете»: бюджет не тратится.
func TestReviewFreeReviewerNeverSpends(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	spends := 0
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	opts := rvOpts(base, rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree))
	opts.Spend = func() bool {
		spends++
		return false
	}
	reviews := Run(context.Background(), repo, exec, nil, opts)
	if len(reviews) != 1 || reviews[0].State != StateDone {
		t.Fatalf("ожидали вызов бесплатного ревьюера, получили %+v", reviews)
	}
	if spends != 0 {
		t.Errorf("бесплатный ревьюер не должен трогать бюджет, вызовов Spend: %d", spends)
	}
}

// Сценарий «Срок профиля больше срока команды»: срок — минимум из timeout_min
// профиля (или 10 минут без него) и срока агента команды.
func TestReviewTimeoutProfileCappedByAgentTimeout(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	var mu sync.Mutex
	var timeouts []time.Duration
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		mu.Lock()
		timeouts = append(timeouts, req.Timeout)
		mu.Unlock()
		return rvApprove(), nil
	}}
	cases := []struct {
		timeoutMin int
		agent      time.Duration
		want       time.Duration
	}{
		{30, 15 * time.Minute, 15 * time.Minute},
		{0, 0, 10 * time.Minute},
		{5, time.Hour, 5 * time.Minute},
	}
	for _, c := range cases {
		prof := rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)
		prof.TimeoutMin = c.timeoutMin
		opts := rvOpts(base, prof)
		opts.AgentTimeout = c.agent
		Run(context.Background(), repo, exec, nil, opts)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(timeouts) != len(cases) {
		t.Fatalf("ожидали %d вызовов, получили %d", len(cases), len(timeouts))
	}
	for i, c := range cases {
		if timeouts[i] != c.want {
			t.Errorf("случай %d: ожидали срок %v, получили %v", i, c.want, timeouts[i])
		}
	}
}

// Отмена во время работы ревьюера: interrupted, а не failed.
func TestReviewInterruptedDuringCall(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		close(entered)
		<-ctx.Done()
		return executor.ExecResult{}, ctx.Err()
	}}
	done := make(chan []Review)
	go func() {
		done <- Run(ctx, repo, exec, nil, rvOpts(base,
			rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	}()
	<-entered
	cancel()
	reviews := <-done
	if len(reviews) != 1 || reviews[0].State != StateInterrupted {
		t.Fatalf("ожидали interrupted, получили %+v", reviews)
	}
}

// Уже отменённый контекст: ни одного вызова и ни одного Spend, все записи —
// interrupted.
func TestReviewAlreadyCancelledContext(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	spends := 0
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	opts := rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree),
		rvProfile("gemini", config.KindClaudeSub, "gemini", config.LanePaid))
	opts.Spend = func() bool {
		spends++
		return true
	}
	reviews := Run(ctx, repo, exec, nil, opts)
	if len(reviews) != 2 {
		t.Fatalf("ожидали 2 записи, получили %d", len(reviews))
	}
	for i, r := range reviews {
		if r.State != StateInterrupted {
			t.Errorf("запись %d: ожидали interrupted, получили %q", i, r.State)
		}
		if r.Family != opts.Reviewers[i].Family || r.Model != opts.Reviewers[i].Model {
			t.Errorf("запись %d без семейства или модели: %+v", i, r)
		}
	}
	if len(exec.requests()) != 0 || spends != 0 {
		t.Errorf("отменённый контекст: вызовов %d, Spend %d", len(exec.requests()), spends)
	}
}

// Копию создать не удалось — failed, бюджет при этом не потрачен (копия
// создаётся до Spend).
func TestReviewWorkspaceFailureKeepsBudget(t *testing.T) {
	repo, _ := rvInitRepo(t, false)
	spends := 0
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	opts := rvOpts("deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		rvProfile("glm", config.KindClaudeSub, "glm", config.LanePaid))
	opts.Spend = func() bool {
		spends++
		return true
	}
	reviews := Run(context.Background(), repo, exec, nil, opts)
	if len(reviews) != 1 || reviews[0].State != StateFailed {
		t.Fatalf("ожидали failed, получили %+v", reviews)
	}
	if spends != 0 {
		t.Errorf("бюджет не должен тратиться на неудавшуюся копию, вызовов Spend: %d", spends)
	}
	if len(exec.requests()) != 0 {
		t.Errorf("вызов не должен состояться, вызовов: %d", len(exec.requests()))
	}
}

// Hод ревьюеров: OnProgress получает номер ревьюера с 1.
func TestReviewOnProgressIndexFromOne(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	var mu sync.Mutex
	indexes := map[int]bool{}
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.OnProgress != nil {
			req.OnProgress(executor.AgentProgress{Tool: "Read"})
		}
		return rvApprove(), nil
	}}
	opts := rvOpts(base,
		rvProfile("a", config.KindClaudeSub, "glm", config.LaneFree),
		rvProfile("b", config.KindClaudeSub, "gemini", config.LaneFree))
	opts.OnProgress = func(index int, _ executor.AgentProgress) {
		mu.Lock()
		indexes[index] = true
		mu.Unlock()
	}
	Run(context.Background(), repo, exec, nil, opts)
	if !indexes[1] || !indexes[2] || len(indexes) != 2 {
		t.Errorf("номера ревьюеров должны идти с 1: %v", indexes)
	}
}

// Сценарий «Ответ по схеме».
func TestReviewParsesStructuredResponse(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{
			StructuredOutput: json.RawMessage(`{"verdict":"concerns","summary":"risky change","findings":[{"severity":"high","file":"calc.go","line":12,"text":"negative input panics"}]}`),
		}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	if len(reviews) != 1 {
		t.Fatalf("ожидали 1 запись, получили %d", len(reviews))
	}
	r := reviews[0]
	if r.State != StateDone || r.Verdict != "concerns" || r.Summary != "risky change" {
		t.Fatalf("ожидали done/concerns, получили %+v", r)
	}
	if len(r.Findings) != 1 || r.Findings[0].Severity != "high" || r.Findings[0].File != "calc.go" || r.Findings[0].Line != 12 {
		t.Errorf("замечание разобрано неверно: %+v", r.Findings)
	}
}

// Сценарий «Ответ не по схеме»: текст сохраняется с выводом unstructured.
func TestReviewKeepsUnstructuredResponse(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{ResultText: "I looked at the patch and it seems fine overall"}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	r := reviews[0]
	if r.State != StateDone || r.Verdict != "unstructured" {
		t.Fatalf("ожидали done/unstructured, получили %+v", r)
	}
	if r.Summary != "I looked at the patch and it seems fine overall" {
		t.Errorf("резюме должно нести текст ответа: %q", r.Summary)
	}
	if len(r.Findings) != 0 {
		t.Errorf("замечаний быть не должно: %+v", r.Findings)
	}
}

// Неизвестный verdict при непустом тексте — тот же unstructured.
func TestReviewUnknownVerdictIsUnstructured(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{StructuredOutput: json.RawMessage(`{"verdict":"approve_all","summary":"x"}`)}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	r := reviews[0]
	if r.State != StateDone || r.Verdict != "unstructured" {
		t.Fatalf("ожидали done/unstructured, получили %+v", r)
	}
}

// Сценарий «Пустой ответ»: completed без текста — failed с причиной.
func TestReviewEmptyResponseFails(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	r := reviews[0]
	if r.State != StateFailed || strings.TrimSpace(r.Reason) == "" {
		t.Fatalf("ожидали failed с причиной, получили %+v", r)
	}
}

// Отказ агента (IsError) — failed с причиной из текста ответа.
func TestReviewAgentErrorFails(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{IsError: true, ResultText: "rate limit exceeded"}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	r := reviews[0]
	if r.State != StateFailed || !strings.Contains(r.Reason, "rate limit exceeded") {
		t.Fatalf("ожидали failed с причиной, получили %+v", r)
	}
}

// Ошибка исполнителя при неотменённом контексте — failed.
func TestReviewExecErrorFails(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{}, errors.New("cannot start agent")
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	r := reviews[0]
	if r.State != StateFailed || !strings.Contains(r.Reason, "cannot start agent") {
		t.Fatalf("ожидали failed с причиной, получили %+v", r)
	}
}

// Истечение срока одного ревьюера — timed_out.
func TestReviewTimedOut(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{TimedOut: true}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	if len(reviews) != 1 || reviews[0].State != StateTimedOut {
		t.Fatalf("ожидали timed_out, получили %+v", reviews)
	}
}

// Неизвестный уровень замечания становится low; отрицательная строка — «неизвестна»
// (ноль, поле omitempty).
func TestReviewNormalizesFindings(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{StructuredOutput: json.RawMessage(`{"verdict":"concerns","summary":"s","findings":[{"severity":"critical","file":"a.go","line":-3,"text":"t"},{"severity":" High","text":"t"},{"severity":"odd","text":"t"}]}`)}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)))
	f := reviews[0].Findings
	if len(f) != 3 || f[0].Severity != "high" || f[0].Line != 0 || f[1].Severity != "high" || f[2].Severity != "medium" {
		t.Fatalf("нормализация замечания неверна: %+v", f)
	}
}

// Режим только чтения, схема, песочница и игнор настроек уходят в запрос.
func TestReviewExecRequestShape(t *testing.T) {
	repo, base := rvInitRepo(t, true)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	prof := rvProfile("glm", config.KindClaudeSub, "glm", config.LaneFree)
	opts := rvOpts(base, prof)
	opts.IgnoreRepoSettings = true
	Run(context.Background(), repo, exec, nil, opts)
	req := exec.requests()[0]
	if req.Mode != executor.ModeReadOnly {
		t.Errorf("ожидали режим только чтения, получили %q", req.Mode)
	}
	if req.JSONSchema != ReviewJSONSchema {
		t.Errorf("схема ответа не передана")
	}
	if !req.IgnoreRepoSettings {
		t.Errorf("IgnoreRepoSettings не дошёл до запроса")
	}
	if req.Profile.Name != "glm" {
		t.Errorf("профиль в запросе: %q", req.Profile.Name)
	}
	if !strings.Contains(req.Prompt, "Always handle negative numbers.") {
		t.Errorf("правила базы не попали в запрос")
	}
}

// codex-subscription 2.2 «Замечание без строки»: строгая схема требует file и
// line, модель присылает null — замечание попадает в отчёт без места,
// состояние ревьюера — done.
func TestReviewFindingWithNullPlace(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return executor.ExecResult{StructuredOutput: json.RawMessage(
			`{"verdict":"concerns","summary":"s","findings":[{"severity":"low","file":null,"line":null,"text":"t"}]}`)}, nil
	}}
	reviews := Run(context.Background(), repo, exec, nil, rvOpts(base,
		rvProfile("gpt", config.KindClaudeSub, "gemini", config.LaneFree)))
	if len(reviews) != 1 {
		t.Fatalf("ожидали 1 запись, получили %d", len(reviews))
	}
	if reviews[0].State != StateDone {
		t.Fatalf("состояние %q, reason %q", reviews[0].State, reviews[0].Reason)
	}
	if len(reviews[0].Findings) != 1 {
		t.Fatalf("замечаний %d, ожидали 1", len(reviews[0].Findings))
	}
	f := reviews[0].Findings[0]
	if f.File != "" || f.Line != 0 || f.Text != "t" || f.Severity != SeverityLow {
		t.Fatalf("замечание %+v", f)
	}
}

// gui-agents-panel-history, cli-run «Пропущенный ревьюер»: OnStart получают только
// допущенные ревьюеры, с номером в списке с 1.
func TestReviewOnStartOnlyForAdmitted(t *testing.T) {
	repo, base := rvInitRepo(t, false)
	exec := &rvStubExec{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		return rvApprove(), nil
	}}
	var mu sync.Mutex
	var started []int
	opts := rvOpts(base,
		rvProfile("opus", config.KindClaudeSub, "claude", config.LanePaid),
		rvProfile("glm", config.KindAPI, "glm", config.LaneFree))
	opts.OnStart = func(index int) {
		mu.Lock()
		started = append(started, index)
		mu.Unlock()
	}
	Run(context.Background(), repo, exec, nil, opts)
	if len(started) != 1 || started[0] != 2 {
		t.Fatalf("OnStart получили %v, ожидаем только допущенного ревьюера №2", started)
	}
}
