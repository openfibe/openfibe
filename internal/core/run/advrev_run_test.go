package run

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// arvExec — исполнитель прогона: ревьюеры (профили kind api) отдельно от остальных ролей.
type arvExec struct {
	mu     sync.Mutex
	review func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
	rest   func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error)
	asked  []executor.ExecRequest // запросы ревьюеров
	others int                    // вызовы ролей роя после первого ревьюера
}

func (e *arvExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if req.Profile.Kind == config.KindAPI {
		e.mu.Lock()
		e.asked = append(e.asked, req)
		e.mu.Unlock()
		return e.review(ctx, req)
	}
	e.mu.Lock()
	if len(e.asked) > 0 {
		e.others++
	}
	e.mu.Unlock()
	return e.rest(ctx, req)
}

func (e *arvExec) names() []string {
	var out []string
	for _, r := range e.asked {
		out = append(out, r.Profile.Name)
	}
	slices.Sort(out)
	return out
}

func arvConcerns() executor.ExecResult {
	return executor.ExecResult{StructuredOutput: json.RawMessage(
		`{"verdict":"concerns","summary":"check it","findings":[{"severity":"high","file":"calc.go","line":12,"text":"overflow"}]}`)}
}

func arvSays(context.Context, executor.ExecRequest) (executor.ExecResult, error) {
	return arvConcerns(), nil
}

// arvSwarm — рой с двумя зелёными кандидатами и судьёй, выбравшим B.
func arvSwarm(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	if isJudgeCall(req) {
		return judgeAnswer("winner", "B"), nil
	}
	writeFix(req)
	return executor.ExecResult{}, nil
}

// arvConfig — testConfig с ревьюерами names у balanced и quality; glm и gemini платные, own бесплатный.
func arvConfig(names ...string) *config.Config {
	c := testConfig()
	for name, lane := range map[string]config.Lane{"glm": config.LanePaid, "gemini": config.LanePaid, "own": config.LaneFree} {
		c.Profiles[name] = config.Profile{Name: name, Kind: config.KindAPI, Family: name, Lane: lane, BaseURL: "https://" + name + ".test", Model: name + "-1"}
	}
	c.Profiles["opus-api"] = config.Profile{Name: "opus-api", Kind: config.KindAPI, Family: "Claude", Lane: config.LanePaid, BaseURL: "https://a.test", Model: "opus"}
	c.Modes.Balanced = &config.ModeSettings{Reviewers: names}
	c.Modes.Quality = &config.ModeSettings{Reviewers: names}
	return c
}

func arvSpec(repoDir, id string, names ...string) RunSpec {
	s := uxSpec(repoDir, id)
	s.Config = arvConfig(names...)
	return s
}

func arvStates(rs []review.Review) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Profile+":"+string(r.State))
	}
	return out
}

// Сценарии «Два ревьюера читают победителя», «Все ревьюеры против», «Порядок шагов»,
// «Отчёт до ревью», «Ревьюеры в отчёте прогона», «Платный вызов виден сразу».
func TestAdvRevTwoReviewersReadWinner(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &eventRecorder{}
	spec := arvSpec(repoDir, "arv-two", "glm", "gemini")
	spec.OnEvent = rec.handle
	reportPath := filepath.Join(repoDir, ".fibe", "runs", "arv-two", "report.json")
	ex := &arvExec{rest: arvSwarm}
	ex.review = func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		data, err := os.ReadFile(reportPath)
		if err != nil || !strings.Contains(string(data), `"branch": "fibe/arv-two"`) || !strings.Contains(string(data), "READY_FOR_REVIEW") {
			t.Errorf("до первого ревьюера отчёт с веткой должен лежать на диске: %v", err)
		}
		calc, _ := os.ReadFile(filepath.Join(req.WorkDir, "calc.go"))
		if strings.Contains(string(calc), "Add складывает") {
			t.Errorf("рабочая копия ревьюера не должна содержать код победителя")
		}
		return arvConcerns(), nil
	}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 2 || rep.Repair != nil || rep.Escalated || ex.others != 0 {
		t.Fatalf("ревьюеры изменили прогон: %s #%d repair=%v esc=%v после=%d", rep.Status, rep.WinnerIndex, rep.Repair, rep.Escalated, ex.others)
	}
	if got := arvStates(rep.Reviews); !slices.Equal(got, []string{"glm:done", "gemini:done"}) || !slices.Equal(ex.names(), []string{"gemini", "glm"}) {
		t.Fatalf("записи %v, вызовы %v", got, ex.names())
	}
	for _, r := range ex.asked {
		if r.Mode != executor.ModeReadOnly || !strings.Contains(r.Prompt, "// Add складывает") || !strings.Contains(r.Prompt, uxTaskPrompt) {
			t.Fatalf("запрос ревьюера: режим %s\n%s", r.Mode, r.Prompt)
		}
		if strings.Contains(r.Prompt, "func Add(a, b int) int { return a + b }") {
			t.Fatal("в запросе патч другого кандидата")
		}
	}
	if rep.PaidCalls != 3 { // судья и два ревьюера
		t.Fatalf("paid_calls = %d", rep.PaidCalls)
	}
	m := readReportMap(t, rep.RunDir)
	if rs, _ := m["reviews"].([]any); len(rs) != 2 {
		t.Fatalf("reviews в report.json: %v", m["reviews"])
	}
	if mode, _ := m["mode"].(map[string]any); len(mode["reviewers"].([]any)) != 2 {
		t.Fatalf("mode.reviewers в report.json: %v", m["mode"])
	}
	stages := rec.stages()
	if n := len(stages); n < 2 || stages[n-2] != StageBranch || stages[n-1] != StageReview {
		t.Fatalf("шаги: %v", stages)
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusReadyForReview {
		t.Fatalf("последнее событие: %+v", last)
	}
	done, started := map[int]string{}, []string{}
	for _, ev := range rec.events {
		if ev.Kind == EventReviewStart {
			started = append(started, ev.Reviewer)
			if want := modelOf(spec.Config.Profiles[ev.Reviewer]); ev.Model != want || !ev.Paid {
				t.Errorf("review_start %s: модель %q, платный %v; ожидали %q", ev.Reviewer, ev.Model, ev.Paid, want)
			}
		}
		if ev.Kind == EventReviewDone {
			done[ev.Index] = ev.Review.Profile + ":" + string(ev.Review.State)
		}
	}
	if !slices.Equal(started, []string{"glm", "gemini"}) {
		t.Fatalf("события review_start: %v", started)
	}
	if len(done) != 2 || done[1] != "glm:done" || done[2] != "gemini:done" {
		t.Fatalf("события review_done: %v", done)
	}
	paid := 0
	for _, ev := range rec.events {
		if ev.Kind == EventPaidCall {
			paid = ev.PaidCalls
		}
	}
	if paid != 3 {
		t.Fatalf("последний paid_call = %d", paid)
	}
}

// Сценарий «Ревьюеров нет в конфиге» и SkipReviewers: ни вызовов, ни шага, ни поля.
func TestAdvRevNoReviewers(t *testing.T) {
	t.Parallel()
	for _, skip := range []bool{false, true} {
		names := []string{}
		if skip {
			names = []string{"glm"}
		}
		repoDir := initDemoRepo(t)
		rec := &eventRecorder{}
		spec := arvSpec(repoDir, "arv-none", names...)
		spec.OnEvent, spec.SkipReviewers = rec.handle, skip
		ex := &arvExec{rest: arvSwarm, review: arvSays}
		rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
		if err != nil || rep.Status != StatusReadyForReview {
			t.Fatalf("%v %v", rep, err)
		}
		m := readReportMap(t, rep.RunDir)
		_, has := m["reviews"]
		_, hasMode := m["mode"].(map[string]any)["reviewers"]
		if len(ex.asked) != 0 || has || hasMode || slices.Contains(rec.stages(), StageReview) {
			t.Fatalf("skip=%v: вызовов %d, reviews %v, mode.reviewers %v, шаги %v", skip, len(ex.asked), has, hasMode, rec.stages())
		}
		if len(names) > 0 && len(spec.Config.Modes.Balanced.Reviewers) != 1 {
			t.Fatal("SkipReviewers испортил конфиг")
		}
	}
}

// Сценарий «Победителя нет»: JUDGE_UNAVAILABLE ревьюеров не зовёт, а fibe select — зовёт
// («Выбор со второго раза»); при исчерпанном бюджете запись — пропуск.
func TestAdvRevSelectAfterJudgeUnavailable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		id   string
		max  int
		want string
	}{{"arv-sel", 4, "glm:done"}, {"arv-sel0", 2, "glm:skipped"}} {
		repoDir := initDemoRepo(t)
		ex := &arvExec{review: arvSays}
		ex.rest = func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			if isJudgeCall(req) {
				return executor.ExecResult{IsError: true, ResultText: "limit"}, nil
			}
			return arvSwarm(ctx, req)
		}
		spec := arvSpec(repoDir, tc.id, "glm")
		spec.MaxPaidCalls = tc.max
		rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
		if err != nil || rep.Status != StatusJudgeUnavailable || rep.Reviews != nil || len(ex.asked) != 0 {
			t.Fatalf("подготовка: %+v %v", rep, err)
		}
		ex.rest = arvSwarm
		sel := selectSpec(repoDir, tc.id)
		sel.Config = spec.Config
		rep, err = NewEngine(ex, uxProber()).SelectTask(context.Background(), sel)
		if err != nil || rep.Status != StatusReadyForReview {
			t.Fatalf("select: %+v %v", rep, err)
		}
		if got := arvStates(rep.Reviews); !slices.Equal(got, []string{tc.want}) {
			t.Fatalf("%s: записи %v", tc.id, got)
		}
		if rep.PaidCalls > tc.max {
			t.Fatalf("%s: paid_calls %d > %d", tc.id, rep.PaidCalls, tc.max)
		}
		if rs, _ := readReportMap(t, rep.RunDir)["reviews"].([]any); len(rs) != 1 {
			t.Fatalf("%s: reviews не записаны", tc.id)
		}
	}
}

// Сценарии «Бюджета хватает на одного» и «Бесплатный ревьюер при исчерпанном бюджете».
func TestAdvRevBudget(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ex := &arvExec{rest: arvSwarm, review: arvSays}
	spec := arvSpec(repoDir, "arv-budget", "glm", "gemini", "own")
	spec.MaxPaidCalls = 2 // судья и один ревьюер
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if got := arvStates(rep.Reviews); !slices.Equal(got, []string{"glm:done", "gemini:skipped", "own:done"}) {
		t.Fatalf("записи %v", got)
	}
	if rep.PaidCalls != 2 || !strings.Contains(rep.Reviews[1].Reason, "paid call budget") {
		t.Fatalf("paid_calls %d, причина %q", rep.PaidCalls, rep.Reviews[1].Reason)
	}
}

// Сценарий «Победил платный кандидат»: ревьюер семейства claude пропущен, glm читает платный патч.
func TestAdvRevPaidWinnerSkipsSameFamily(t *testing.T) {
	t.Parallel()
	q := &qcfExec{paid: qcfWrite(qcfGreenPaid)}
	ex := &arvExec{rest: q.Run, review: arvSays}
	repoDir := initDemoRepo(t)
	spec := arvSpec(repoDir, "arv-paid", "opus-api", "glm")
	spec.Slider = SliderQuality
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.AuthorFamily != "claude" {
		t.Fatalf("%+v %v", rep, err)
	}
	if got := arvStates(rep.Reviews); !slices.Equal(got, []string{"opus-api:skipped", "glm:done"}) {
		t.Fatalf("записи %v", got)
	}
	if !strings.Contains(rep.Reviews[0].Reason, "claude") || !strings.Contains(ex.asked[0].Prompt, qcfPaidMark) {
		t.Fatalf("причина %q", rep.Reviews[0].Reason)
	}
	if q.critics != 1 {
		t.Fatalf("критик-консультант работает как прежде, вызовов %d", q.critics)
	}
}

// Сценарий «Прерывание во время ревью-советников»: ветка и статус остаются.
func TestAdvRevInterrupted(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan struct{})
	rec := &eventRecorder{}
	ex := &arvExec{rest: arvSwarm}
	ex.review = func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Profile.Name == "glm" {
			defer close(first)
			return arvConcerns(), nil
		}
		<-first
		cancel()
		return waitCanceled(ctx)
	}
	spec := arvSpec(repoDir, "arv-int", "glm", "gemini")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(ex, uxProber()).RunTask(ctx, spec)
	if err != nil {
		t.Fatalf("готовый результат — не ошибка: %v", err)
	}
	if rep.Status != StatusReadyForReview || rep.Error != "" || rep.PaidCalls != 3 || !branchExists(t, repoDir, "fibe/arv-int") {
		t.Fatalf("%s %q paid=%d", rep.Status, rep.Error, rep.PaidCalls)
	}
	if got := arvStates(rep.Reviews); !slices.Equal(got, []string{"glm:done", "gemini:interrupted"}) {
		t.Fatalf("записи %v", got)
	}
	if m := readReportMap(t, rep.RunDir); m["status"] != "READY_FOR_REVIEW" || len(m["reviews"].([]any)) != 2 {
		t.Fatalf("report.json: %v", m["status"])
	}
	if last := rec.events[len(rec.events)-1]; last.Kind != EventTaskDone || last.Status != StatusReadyForReview {
		t.Fatalf("последнее событие %+v", last)
	}
}

// Отчёт не записался до ревью — ревьюеры не запускаются.
func TestAdvRevSaveFailureStopsReview(t *testing.T) {
	e := NewEngine(&arvExec{review: arvSays}, uxProber())
	rep := &RunReport{TaskID: "t", MaxPaidCalls: 4}
	err := e.reviewWinner(context.Background(), nil, rep, newEmitter(nil, "t"), reviewInput{
		names: []string{"glm"}, config: arvConfig("glm"),
		save: func(*RunReport) error { return errors.New("disk full") },
	})
	if !errors.Is(err, ErrSaveArtifacts) || rep.Reviews != nil || rep.PaidCalls != 0 {
		t.Fatalf("%v %+v", err, rep.Reviews)
	}
}

// Сценарий «Ход ревьюеров»: события роли reviewer с номером и целью.
func TestAdvRevProgressEvents(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	rec := &eventRecorder{}
	ex := &arvExec{rest: arvSwarm}
	ex.review = func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		req.OnProgress(executor.AgentProgress{Tool: "read_file", Target: "calc.go"})
		return arvConcerns(), nil
	}
	spec := arvSpec(repoDir, "arv-prog", "glm", "gemini")
	spec.OnEvent = rec.handle
	if _, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	started := false
	var idx []int
	for _, ev := range rec.events {
		if ev.Kind == EventStageStart && ev.Stage == StageReview {
			started = true
		}
		if ev.Kind == EventAgentProgress && ev.Role == RoleReviewer {
			if !started || ev.Progress.Target != "calc.go" {
				t.Fatalf("событие %+v", ev)
			}
			idx = append(idx, ev.Index)
		}
	}
	slices.Sort(idx)
	if !slices.Equal(idx, []int{1, 2}) {
		t.Fatalf("номера %v", idx)
	}
}

// Сценарий «Запись готова раньше остальных»: пропуск виден, пока другой работает.
func TestAdvRevDoneEventEarly(t *testing.T) {
	repoDir := initDemoRepo(t)
	skipped := make(chan struct{})
	ex := &arvExec{rest: arvSwarm}
	ex.review = func(ctx context.Context, _ executor.ExecRequest) (executor.ExecResult, error) {
		select {
		case <-skipped:
		case <-time.After(10 * time.Second):
			t.Error("записи пропущенного нет, пока работает другой")
		}
		return arvConcerns(), nil
	}
	spec := arvSpec(repoDir, "arv-early", "glm", "gemini")
	spec.MaxPaidCalls = 2
	spec.OnEvent = func(ev Event) {
		if ev.Kind == EventReviewDone && ev.Review.State == review.StateSkipped {
			close(skipped)
		}
	}
	if _, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
}

// Песочница доходит до ревьюера: в run — средой, в select — запретом настроек
// репозитория; без песочницы ни того ни другого. Изоляция и срок — из команды.
func TestAdvRevSandboxReachesReviewer(t *testing.T) {
	t.Parallel()
	for _, boxed := range []bool{true, false} {
		repoDir := initDemoRepo(t)
		judge := false
		ex := &arvExec{review: arvSays}
		ex.rest = func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			if isJudgeCall(req) && !judge {
				return executor.ExecResult{IsError: true, ResultText: "limit"}, nil
			}
			return arvSwarm(ctx, req)
		}
		var env sandbox.Env
		prepare := func(id string) RunSpec {
			spec := arvSpec(repoDir, id, "glm")
			if boxed {
				env = &rsbxEnv{}
				spec.GateCmd, spec.Sandbox = rsbxGateCmd, env
			}
			spec.AgentTimeout = 3 * time.Minute
			return spec
		}
		// select по отчёту такого прогона.
		spec := prepare("arv-box-sel")
		rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
		if err != nil || rep.Status != StatusJudgeUnavailable {
			t.Fatalf("подготовка: %+v %v", rep, err)
		}
		judge = true
		sel := selectSpec(repoDir, "arv-box-sel")
		sel.Config, sel.AgentTimeout = spec.Config, 2*time.Minute
		if _, err := NewEngine(ex, uxProber()).SelectTask(context.Background(), sel); err != nil {
			t.Fatal(err)
		}
		// run целиком.
		spec = prepare("arv-box-run")
		spec.IsolatedSnapshot = true
		isolated := false
		ex.review = func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			// У снимка свой каталог .git, у обычной рабочей копии .git — файл.
			fi, err := os.Stat(filepath.Join(req.WorkDir, ".git"))
			isolated = err == nil && fi.IsDir()
			return arvConcerns(), nil
		}
		if _, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec); err != nil {
			t.Fatal(err)
		}
		if len(ex.asked) != 2 {
			t.Fatalf("boxed=%v: вызовов ревьюера %d", boxed, len(ex.asked))
		}
		inSelect, inRun := ex.asked[0], ex.asked[1]
		if inSelect.IgnoreRepoSettings != boxed || inSelect.Timeout != 2*time.Minute {
			t.Errorf("boxed=%v, select: IgnoreRepoSettings=%v срок %s", boxed, inSelect.IgnoreRepoSettings, inSelect.Timeout)
		}
		if inRun.Sandbox != env || inRun.Timeout != 3*time.Minute || !isolated {
			t.Errorf("boxed=%v, run: среда %v срок %s изоляция %v", boxed, inRun.Sandbox, inRun.Timeout, isolated)
		}
	}
}
