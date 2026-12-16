package run

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
)

// gui-agents-panel-history, спека cli-run «Счёт вызовов и токенов прогона»
// и «Счёт прогона в событиях и отчёте»: счёт по полосам, события run_usage
// и поле usage отчёта.

func usageNum(n int) *int { return &n }

func lastUsage(t *testing.T, rec *eventRecorder) Usage {
	t.Helper()
	var last Usage
	found := false
	for _, ev := range rec.events {
		if ev.Kind == EventRunUsage {
			last = ev.Usage
			found = true
		}
	}
	if !found {
		t.Fatalf("в событиях нет ни одного run_usage")
	}
	return last
}

func countRunUsage(t *testing.T, rec *eventRecorder) int {
	t.Helper()
	n := 0
	for _, ev := range rec.events {
		if ev.Kind == EventRunUsage {
			n++
		}
	}
	return n
}

// Сценарий «Счёт по полосам»: планировщик 100/10, два бесплатных кандидата
// по 1 000/50, судья 200/20. Параллельные кандидаты — прогон с -race.
func TestRunUsageByLane(t *testing.T) {
	repoDir := plRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.JSONSchema == planner.JSONSchema {
			raw, _ := json.Marshal(plPlan())
			return executor.ExecResult{StructuredOutput: raw, InputTokens: 100, OutputTokens: 10}, nil
		}
		if isJudgeCall(req) {
			r := judgeAnswer("winner", "B")
			r.InputTokens, r.OutputTokens = 200, 20
			return r, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0, InputTokens: 1000, OutputTokens: 50}, nil
	}}
	rec := &eventRecorder{}
	spec := plDoSpec(repoDir, "u-lane")
	// Сценарий: ровно два бесплатных кандидата.
	spec.Config.Modes.Balanced = &config.ModeSettings{Candidates: usageNum(2)}
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	want := Usage{
		Paid: Spend{Calls: 2, InputTokens: 300, OutputTokens: 30},
		Free: Spend{Calls: 2, InputTokens: 2000, OutputTokens: 100},
	}
	if got := lastUsage(t, rec); got != want {
		t.Fatalf("последний счёт событий %+v, ожидаем %+v", got, want)
	}
	if rep.Usage == nil || *rep.Usage != want {
		t.Fatalf("счёт отчёта %+v, ожидаем %+v", rep.Usage, want)
	}
	if rep.Usage.Paid.Calls != rep.PlanPaidCalls+rep.PaidCalls {
		t.Fatalf("платных %d, план %d + прогон %d", rep.Usage.Paid.Calls, rep.PlanPaidCalls, rep.PaidCalls)
	}
}

// Сценарий «Пропущенный ревьюер»: один бесплатный ревьюер пропущен из-за
// семейства автора, второй отработал — бесплатных вызовов +1.
func TestRunUsageSkippedReviewer(t *testing.T) {
	repoDir := initDemoRepo(t)
	cfg := testConfig()
	cfg.Profiles["rev-qwen"] = config.Profile{Name: "rev-qwen", Kind: config.KindAPI, Family: "qwen", Lane: config.LaneFree, BaseURL: "https://rev-qwen.test", Model: "rev-qwen-1"}
	cfg.Profiles["rev-llama"] = config.Profile{Name: "rev-llama", Kind: config.KindAPI, Family: "llama", Lane: config.LaneFree, BaseURL: "https://rev-llama.test", Model: "rev-llama-1"}
	cfg.Modes.Balanced = &config.ModeSettings{Reviewers: []string{"rev-qwen", "rev-llama"}}

	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Name == "rev-llama" {
			raw := json.RawMessage(`{"verdict":"concerns","summary":"посмотреть","findings":[]}`)
			return executor.ExecResult{StructuredOutput: raw, InputTokens: 111, OutputTokens: 11}, nil
		}
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-rev")
	spec.Config = cfg
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	got := lastUsage(t, rec)
	if got.Free.Calls != 3 {
		t.Fatalf("бесплатных вызовов %d (2 кандидата + 1 отработавший ревьюер), ожидаем 3", got.Free.Calls)
	}
	if got.Free.InputTokens != 111 || got.Free.OutputTokens != 11 {
		t.Fatalf("токены ревьюера не вошли: %+v", got.Free)
	}
	if got.Paid.Calls != 1 {
		t.Fatalf("платных вызовов %d, ожидаем 1 (судья)", got.Paid.Calls)
	}
}

// Сценарий «Прерванный кандидат»: прогон прерван, пока работает бесплатный
// кандидат; исполнитель токенов не вернул — вызов в счёте, токены не изменились.
func TestRunUsageInterruptedCandidate(t *testing.T) {
	repoDir := initDemoRepo(t)
	rec := &eventRecorder{}
	var cstarts atomic.Int32
	spec := uxSpec(repoDir, "u-int")
	spec.OnEvent = func(ev Event) {
		if ev.Kind == EventCandidateStart {
			cstarts.Add(1)
		}
		rec.handle(ev)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		<-ctx.Done()
		return executor.ExecResult{}, ctx.Err()
	}}
	go func() {
		for cstarts.Load() < 2 {
			time.Sleep(2 * time.Millisecond)
		}
		cancel()
	}()
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED, получили %+v (%v)", rep, err)
	}
	got := lastUsage(t, rec)
	if got.Free.Calls != 2 {
		t.Fatalf("бесплатных вызовов %d, ожидаем 2 (оба кандидата начаты)", got.Free.Calls)
	}
	if got.Free.InputTokens != 0 || got.Free.OutputTokens != 0 {
		t.Fatalf("токены прерванного кандидата изменились: %+v", got.Free)
	}
}

// Сценарий «Критик-консультант»: бесплатный критик прочёл платный патч и
// вернул 500/40 — бесплатная полоса +1 вызов и эти токены; local_*_tokens не меняются.
func TestRunUsageAdvisoryCritic(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		// Критик-консультант: только чтение, бесплатный профиль.
		if req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LaneFree {
			return executor.ExecResult{ExitCode: 0, ResultText: "Совет: проверь переполнение", InputTokens: 500, OutputTokens: 40}, nil
		}
		// Платная эскалация чинит Add.
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
			return executor.ExecResult{ExitCode: 0, InputTokens: 300, OutputTokens: 30}, nil
		}
		// Локальные попытки (кандидаты и repair) баг оставляют: гейт красный.
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-critic")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview || rep.Escalation == nil {
		t.Fatalf("ожидали зелёную эскалацию, получили status=%s escalation=%v", rep.Status, rep.Escalation != nil)
	}
	got := lastUsage(t, rec)
	// 2 кандидата + repair(1) + критик — бесплатные; токены бесплатных — только критик.
	if got.Free.Calls != 4 {
		t.Fatalf("бесплатных вызовов %d, ожидаем 4 (2 кандидата + repair + критик)", got.Free.Calls)
	}
	if got.Free.InputTokens != 500 || got.Free.OutputTokens != 40 {
		t.Fatalf("токены критика не вошли: %+v", got.Free)
	}
	if got.Paid.Calls != 1 || got.Paid.InputTokens != 300 || got.Paid.OutputTokens != 30 {
		t.Fatalf("платная полоса: %+v", got.Paid)
	}
	if rep.LocalInTokens != 0 || rep.LocalOutTokens != 0 {
		t.Fatalf("local_*_tokens изменились: %d/%d", rep.LocalInTokens, rep.LocalOutTokens)
	}
}

// Сценарий «Счёт в отчёте»: fibe do потратил один вызов планировщика и два
// платных вызова в прогоне — в счёте report.json и последнего события три платных.
func TestUsageInReportDo(t *testing.T) {
	repoDir := plRepo(t)
	var judgeCalls int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.JSONSchema == planner.JSONSchema {
			raw, _ := json.Marshal(plPlan())
			return executor.ExecResult{StructuredOutput: raw, InputTokens: 100, OutputTokens: 10}, nil
		}
		if isJudgeCall(req) {
			if atomic.AddInt32(&judgeCalls, 1) == 1 {
				r := judgeAnswer("all_incomplete", "")
				return r, nil
			}
			r := judgeAnswer("winner", "A")
			return r, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	rec := &eventRecorder{}
	spec := plDoSpec(repoDir, "u-do")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.PlanPaidCalls != 1 || rep.PaidCalls != 2 {
		t.Fatalf("план %d, прогон %d", rep.PlanPaidCalls, rep.PaidCalls)
	}
	if rep.Usage == nil || rep.Usage.Paid.Calls != 3 {
		t.Fatalf("счёт отчёта %+v, ожидаем 3 платных", rep.Usage)
	}
	if got := lastUsage(t, rec); got.Paid.Calls != 3 {
		t.Fatalf("последнее событие: платных %d", got.Paid.Calls)
	}
	m := readReportMap(t, rep.RunDir)
	u, ok := m["usage"].(map[string]any)
	if !ok {
		t.Fatalf("в report.json нет поля usage")
	}
	paid, _ := u["paid"].(map[string]any)
	if int(paid["calls"].(float64)) != 3 {
		t.Fatalf("report.json: платных %v", paid["calls"])
	}
}

// Сценарий «Повтор судьи»: отчёт с платными вызовами закончился
// JUDGE_UNAVAILABLE, fibe select вызвал судью ещё раз — платных +1,
// прежние токены сохранены.
func TestSelectUsageContinuesJudgeRetry(t *testing.T) {
	repoDir := initDemoRepo(t)
	prevEx := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return rateLimited(rateLimitText), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0, InputTokens: 1000, OutputTokens: 50}, nil
	}}
	prev, err := NewEngine(prevEx, uxProber()).RunTask(context.Background(), uxSpec(repoDir, "u-retry"))
	if err != nil {
		t.Fatalf("подготовительный RunTask: %v", err)
	}
	if prev.Status != StatusJudgeUnavailable || prev.Usage == nil {
		t.Fatalf("подготовка: status=%s usage=%v", prev.Status, prev.Usage != nil)
	}
	if prev.Usage.Paid.Calls != 1 || prev.Usage.Free.InputTokens != 2000 || prev.Usage.Free.OutputTokens != 100 {
		t.Fatalf("счёт подготовки: %+v", prev.Usage)
	}

	ex := &selectExec{answer: func() executor.ExecResult {
		r := judgeAnswer("winner", "B")
		r.InputTokens, r.OutputTokens = 200, 20
		return r
	}}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, "u-retry")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	if rep.Usage == nil || rep.Usage.Paid.Calls != 2 {
		t.Fatalf("счёт после выбора %+v, ожидаем 2 платных", rep.Usage)
	}
	if rep.Usage.Paid.InputTokens != 200 || rep.Usage.Paid.OutputTokens != 20 {
		t.Fatalf("токены судьи выбора: %+v", rep.Usage.Paid)
	}
	if rep.Usage.Free.InputTokens != 2000 || rep.Usage.Free.OutputTokens != 100 || rep.Usage.Free.Calls != 2 {
		t.Fatalf("прежние токены не сохранились: %+v", rep.Usage.Free)
	}
}

// Сценарий «Повтор судьи по старому отчёту»: fibe select по отчёту без счёта —
// выбор выполняется, счёт в отчёте и в событиях не появляется.
func TestSelectUsageOldReportNoUsage(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "u-old")
	// Старый отчёт: поля usage в нём нет.
	m := readReportMap(t, prev.RunDir)
	delete(m, "usage")
	writeReportMap(t, prev.RunDir, m)

	ex := &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}
	rec := &eventRecorder{}
	spec := selectSpec(repoDir, "u-old")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("статус %s", rep.Status)
	}
	if n := countRunUsage(t, rec); n != 0 {
		t.Fatalf("событий run_usage %d, ожидаем 0", n)
	}
	if rep.Usage != nil {
		t.Fatalf("счёт появился: %+v", rep.Usage)
	}
	m2 := readReportMap(t, rep.RunDir)
	if _, ok := m2["usage"]; ok {
		t.Fatalf("в report.json появился usage")
	}
}

// laneCounter считает запуски агентов по полосам профиля: сверка со счётом прогона.
type laneCounter struct {
	inner      executor.Executor
	paid, free atomic.Int32
}

func (c *laneCounter) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Profile.Lane == config.LanePaid {
		c.paid.Add(1)
	} else {
		c.free.Add(1)
	}
	return c.inner.Run(ctx, req)
}

// Сценарий «Счёт по полосам», платный кандидат (--quality) и платный ревьюер:
// платный вызов считается один раз (spend), бесплатный — только у неплатной полосы,
// а Usage.Paid.Calls равен plan_paid_calls + paid_calls.
func TestRunUsagePaidCandidateAndPaidReviewer(t *testing.T) {
	repoDir := initDemoRepo(t)
	q := &qcfExec{paid: qcfWrite(qcfGreenPaid)}
	cnt := &laneCounter{inner: &arvExec{rest: q.Run, review: arvSays}}
	rec := &eventRecorder{}
	spec := arvSpec(repoDir, "u-paidrev", "glm", "own")
	spec.Slider = SliderQuality
	spec.OnEvent = rec.handle
	rep, err := NewEngine(cnt, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if got := arvStates(rep.Reviews); !slices.Equal(got, []string{"glm:done", "own:done"}) {
		t.Fatalf("записи ревьюеров %v", got)
	}
	if rep.Usage == nil {
		t.Fatalf("в отчёте нет счёта")
	}
	if rep.Usage.Paid.Calls != rep.PlanPaidCalls+rep.PaidCalls {
		t.Fatalf("платных в счёте %d, plan_paid_calls %d + paid_calls %d", rep.Usage.Paid.Calls, rep.PlanPaidCalls, rep.PaidCalls)
	}
	if int32(rep.Usage.Paid.Calls) != cnt.paid.Load() {
		t.Fatalf("платных вызовов в счёте %d, запущено агентов %d", rep.Usage.Paid.Calls, cnt.paid.Load())
	}
	if int32(rep.Usage.Free.Calls) != cnt.free.Load() {
		t.Fatalf("бесплатных вызовов в счёте %d, запущено агентов %d: платный ревьюер не должен давать бесплатный вызов", rep.Usage.Free.Calls, cnt.free.Load())
	}
	if got := lastUsage(t, rec); got != *rep.Usage {
		t.Fatalf("последнее событие %+v, отчёт %+v", got, *rep.Usage)
	}
}

// Сценарий «Прерванный кандидат» для дожима: repair(1) вернул токены в момент
// сигнала — они входят в бесплатную полосу, платная не меняется.
func TestRunUsageRepairAbortedKeepsFreeTokens(t *testing.T) {
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var impl atomic.Int32
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LaneFree {
			// Два кандидата роя оставляют баг (гейт красный), третий запуск — repair(1).
			if impl.Add(1) >= 3 {
				cancel()
				return executor.ExecResult{InputTokens: 700, OutputTokens: 30}, nil
			}
		}
		return executor.ExecResult{}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-repair-int")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	if rep == nil || rep.Status != StatusInterrupted {
		t.Fatalf("ожидали INTERRUPTED, получили %+v (%v)", rep, err)
	}
	if impl.Load() != 3 {
		t.Fatalf("repair(1) не запускался: бесплатных implement-вызовов %d", impl.Load())
	}
	got := lastUsage(t, rec)
	if got.Free.InputTokens != 700 || got.Free.OutputTokens != 30 || got.Free.Calls != 3 {
		t.Fatalf("бесплатная полоса %+v, ожидаем 3 вызова и 700/30", got.Free)
	}
	if got.Paid.InputTokens != 0 || got.Paid.OutputTokens != 0 || got.Paid.Calls != 0 {
		t.Fatalf("токены бесплатного дожима ушли в платную полосу: %+v", got.Paid)
	}
	if rep.Usage == nil || *rep.Usage != got {
		t.Fatalf("счёт отчёта %+v, последнего события %+v", rep.Usage, got)
	}
}

// Сценарий «Прерванный кандидат» для платного кандидата роя с прерванным гейтом:
// патч оплачен и сохранён, события итога нет — токены входят в счёт один раз.
func TestRunUsagePaidCandidateGateInterruptedKeepsTokens(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "paid-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isPaidImplCall(req):
			writeFix(req)
			ppSetFlag(req)
			return executor.ExecResult{InputTokens: 400, OutputTokens: 40}, nil
		case isLocalCall(req):
			return waitCanceled(ctx)
		}
		return executor.ExecResult{}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-paid-gate")
	spec.Slider = SliderQuality
	spec.GateCmd = ppGate(started)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	assertInterrupted(t, repoDir, "u-paid-gate", rep, err)
	got := lastUsage(t, rec)
	if got.Paid.Calls != 1 || got.Paid.InputTokens != 400 || got.Paid.OutputTokens != 40 {
		t.Fatalf("платная полоса %+v, ожидаем 1 вызов и 400/40", got.Paid)
	}
	if got.Free.InputTokens != 0 || got.Free.OutputTokens != 0 {
		t.Fatalf("токены платного кандидата ушли в бесплатную полосу: %+v", got.Free)
	}
	if rep.Usage == nil || *rep.Usage != got {
		t.Fatalf("счёт отчёта %+v, последнего события %+v", rep.Usage, got)
	}
}

// «Счёт вызовов и токенов прогона»: бесплатный кандидат ответил, а его гейт прерван —
// токены, которые вернул исполнитель, остаются в счёте.
func TestRunUsageFreeCandidateGateInterruptedKeepsTokens(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "free-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		writeFix(req)
		ppSetFlag(req)
		return executor.ExecResult{InputTokens: 1000, OutputTokens: 50}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-free-gate")
	spec.N = 1
	spec.GateCmd = ppGate(started)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	assertInterrupted(t, repoDir, "u-free-gate", rep, err)
	if got, want := lastUsage(t, rec), (Usage{Free: Spend{Calls: 1, InputTokens: 1000, OutputTokens: 50}}); got != want || rep.Usage == nil || *rep.Usage != want {
		t.Fatalf("счёт событий %+v, отчёта %+v, ожидаем %+v", got, rep.Usage, want)
	}
}

// Эскалация с прерванным гейтом: токены платного результата входят в счёт один раз.
func TestRunUsageEscalationGateInterruptedKeepsTokens(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	started := filepath.Join(t.TempDir(), "esc-gate-started")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ppCancelOnFile(started, cancel)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isPaidImplCall(req) {
			writeFix(req)
			ppSetFlag(req)
			return executor.ExecResult{InputTokens: 300, OutputTokens: 30}, nil
		}
		return executor.ExecResult{}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-esc-gate")
	spec.GateCmd = ppGate(started)
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	assertInterrupted(t, repoDir, "u-esc-gate", rep, err)
	got := lastUsage(t, rec)
	if got.Paid.Calls != 1 || got.Paid.InputTokens != 300 || got.Paid.OutputTokens != 30 {
		t.Fatalf("платная полоса %+v, ожидаем 1 вызов и 300/30", got.Paid)
	}
}

// Сценарий «Счёт по полосам»: токены судьи, отказавшего с ответом исполнителя,
// входят в платную полосу; события stage_usage судьи при отказе нет (cli-run).
func TestRunUsageJudgeRefusalTokens(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			r := rateLimited(rateLimitText)
			r.InputTokens, r.OutputTokens = 77, 7
			return r, nil
		}
		writeFix(req)
		return executor.ExecResult{}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-judge-refuse")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Status != StatusJudgeUnavailable {
		t.Fatalf("ожидали JUDGE_UNAVAILABLE, получили %+v (%v)", rep, err)
	}
	got := lastUsage(t, rec)
	if got.Paid.Calls != 1 || got.Paid.InputTokens != 77 || got.Paid.OutputTokens != 7 {
		t.Fatalf("платная полоса %+v, ожидаем 1 вызов и 77/7", got.Paid)
	}
	for _, ev := range rec.events {
		if ev.Kind == EventStageUsage && ev.Stage == StageJudge {
			t.Fatalf("при отказе судьи stage_usage появляться не должен: %+v", ev)
		}
	}
	if rep.Usage == nil || *rep.Usage != got {
		t.Fatalf("счёт отчёта %+v, последнего события %+v", rep.Usage, got)
	}
}

// Сценарий «Счёт по полосам»: отказавший автор зондов — токены в платной полосе,
// прогон продолжается судьёй.
func TestRunUsageProbeAuthorRefusalTokens(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isProbeCall(req):
			r := rateLimited(rateLimitText)
			r.InputTokens, r.OutputTokens = 55, 5
			return r, nil
		case isJudgeCall(req):
			r := judgeAnswer("winner", "A")
			r.InputTokens, r.OutputTokens = 200, 20
			return r, nil
		case isPaidImplCall(req), isAdvisoryCall(req):
			return executor.ExecResult{}, nil
		}
		writeFix(req)
		return executor.ExecResult{}, nil
	}}
	spec := uxSpec(repoDir, "u-probe-refuse")
	spec.Slider = SliderQuality
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.ProbesUnavailable == "" || rep.Probes != nil {
		t.Fatalf("ожидали отказ зондов: %q", rep.ProbesUnavailable)
	}
	if rep.Usage == nil || rep.Usage.Paid.InputTokens != 255 || rep.Usage.Paid.OutputTokens != 25 {
		t.Fatalf("платные токены %+v, ожидаем 255/25 (зонды 55/5 и судья 200/20)", rep.Usage)
	}
}

// Сценарий «Повтор судьи»: отказ судьи при выборе тоже приносит токены.
func TestSelectUsageJudgeRefusalTokens(t *testing.T) {
	repoDir := initDemoRepo(t)
	prev := runJudgeUnavailable(t, repoDir, "u-sel-refuse")
	if prev.Usage == nil || prev.Usage.Paid.Calls != 1 {
		t.Fatalf("подготовка: %+v", prev.Usage)
	}
	ex := &selectExec{answer: func() executor.ExecResult {
		r := rateLimited(rateLimitText)
		r.InputTokens, r.OutputTokens = 66, 6
		return r
	}}
	rep, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "u-sel-refuse"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if rep.Status != StatusJudgeUnavailable {
		t.Fatalf("статус %s", rep.Status)
	}
	if rep.Usage == nil || rep.Usage.Paid.Calls != 2 || rep.Usage.Paid.InputTokens != 66 || rep.Usage.Paid.OutputTokens != 6 {
		t.Fatalf("счёт после отказа судьи выбора %+v, ожидаем 2 платных и 66/6", rep.Usage)
	}
}

// Планировщик с двумя попытками: токены каждой попытки входят в счёт по одному
// разу, а нарастающая сумма stage_usage их не задваивает.
func TestRunUsagePlannerTwoAttemptsNoDoubleCount(t *testing.T) {
	repoDir := plRepo(t)
	bad := plInvalid()
	bad.InputTokens, bad.OutputTokens = 100, 10
	good := plAnswer(plPlan())
	good.InputTokens, good.OutputTokens = 200, 20
	ex := &plExec{answers: answers(bad, good)}
	rec := &eventRecorder{}
	spec := plDoSpec(repoDir, "u-plan2")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if rep.PlanPaidCalls != 2 {
		t.Fatalf("plan_paid_calls %d", rep.PlanPaidCalls)
	}
	if rep.Usage == nil || rep.Usage.Paid.InputTokens != 300 || rep.Usage.Paid.OutputTokens != 30 {
		t.Fatalf("токены планировщика в счёте %+v, ожидаем 300/30", rep.Usage)
	}
	if rep.Usage.Paid.Calls != rep.PlanPaidCalls+rep.PaidCalls {
		t.Fatalf("платных %d, план %d + прогон %d", rep.Usage.Paid.Calls, rep.PlanPaidCalls, rep.PaidCalls)
	}
	if got := lastUsage(t, rec); got != *rep.Usage {
		t.Fatalf("последнее событие %+v, отчёт %+v", got, *rep.Usage)
	}
}

// Параллельные кандидаты: события run_usage не убывают ни по одному полю, обработчик
// не вызывается одновременно, итог равен сумме токенов кандидатов. Запускать с -race.
func TestRunUsageParallelCandidatesMonotonic(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		time.Sleep(20 * time.Millisecond)
		writeFix(req)
		return executor.ExecResult{InputTokens: 10, OutputTokens: 1}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "u-par")
	spec.N = 4
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rec.overlap.Load() {
		t.Fatalf("обработчик событий вызывался одновременно")
	}
	var prev Usage
	n := 0
	dec := func(a, b int) bool { return b < a }
	for _, ev := range rec.events {
		if ev.Kind != EventRunUsage {
			continue
		}
		n++
		u := ev.Usage
		if dec(prev.Paid.Calls, u.Paid.Calls) || dec(prev.Paid.InputTokens, u.Paid.InputTokens) || dec(prev.Paid.OutputTokens, u.Paid.OutputTokens) ||
			dec(prev.Free.Calls, u.Free.Calls) || dec(prev.Free.InputTokens, u.Free.InputTokens) || dec(prev.Free.OutputTokens, u.Free.OutputTokens) {
			t.Fatalf("счёт убыл: было %+v, стало %+v", prev, u)
		}
		prev = u
	}
	if n == 0 {
		t.Fatalf("нет событий run_usage")
	}
	if prev.Free.Calls != 4 || prev.Free.InputTokens != 40 || prev.Free.OutputTokens != 4 {
		t.Fatalf("итог бесплатной полосы %+v, ожидаем 4 вызова и 40/4", prev.Free)
	}
	if rep.Usage == nil || *rep.Usage != prev {
		t.Fatalf("счёт отчёта %+v, последнего события %+v", rep.Usage, prev)
	}
}

// Счёт попадает в отчёт и без обработчика событий: он нужен fibe select и окну.
func TestRunUsageInReportWithoutOnEvent(t *testing.T) {
	repoDir := initDemoRepo(t)
	ex := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			r := judgeAnswer("winner", "B")
			r.InputTokens, r.OutputTokens = 200, 20
			return r, nil
		}
		writeFix(req)
		return executor.ExecResult{InputTokens: 1000, OutputTokens: 50}, nil
	}}
	spec := uxSpec(repoDir, "u-noevent")
	spec.OnEvent = nil
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	want := Usage{
		Paid: Spend{Calls: 1, InputTokens: 200, OutputTokens: 20},
		Free: Spend{Calls: 2, InputTokens: 2000, OutputTokens: 100},
	}
	if rep.Usage == nil || *rep.Usage != want {
		t.Fatalf("счёт отчёта %+v, ожидаем %+v", rep.Usage, want)
	}
	m := readReportMap(t, rep.RunDir)
	if _, ok := m["usage"].(map[string]any); !ok {
		t.Fatalf("в report.json нет поля usage")
	}
}

// Пустой эмиттер безопасен: сообщения и счёт на nil не падают.
func TestEmitterNilSafe(t *testing.T) {
	var em *emitter
	em.emit(Event{Kind: EventStageStart})
	em.startFreeCall()
	em.addTokens(true, 1, 1)
	var rep RunReport
	em.stamp(&rep)
	if rep.Usage != nil {
		t.Fatalf("nil-эмиттер не должен писать счёт: %+v", rep.Usage)
	}
}
