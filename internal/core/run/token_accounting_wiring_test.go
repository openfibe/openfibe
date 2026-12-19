package run

// Правки по ревью complete-token-accounting: разводка учёта проверяется через
// настоящие точки входа ролей (fibe do, рой, судья, ревьюеры), а не вызовом
// заглушки вручную; сценарий cli-run «Повтор внутри агента».

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
)

// wiredCall — что роль передала исполнителю.
type wiredCall struct {
	owner, role string
	sink        bool
	paid        bool
}

// wiringExec записывает разводку каждого вызова и, как настоящий адаптер,
// фиксирует обращения в приёмнике: requests обращений и tools инструментов.
type wiringExec struct {
	inner           executor.Executor
	requests, tools int
	mu              sync.Mutex
	calls           []wiredCall
}

func (w *wiringExec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	w.mu.Lock()
	w.calls = append(w.calls, wiredCall{owner: req.UsageOwner, role: req.UsageRole, sink: req.UsageSink != nil, paid: req.Profile.Lane == config.LanePaid})
	w.mu.Unlock()
	res, err := w.inner.Run(ctx, req)
	if s := req.UsageSink; s != nil {
		band := executor.BandFree
		if req.Profile.Lane == config.LanePaid {
			band = executor.BandPaid
		}
		model := executor.AttemptModel(req.Profile)
		n := max(w.requests, 1)
		for i := range n {
			a := s.Plan(req.UsageOwner, req.UsageRole, model, band)
			s.ConfirmSent(a)
			in, out := res.InputTokens/n, res.OutputTokens/n
			s.Observe(a, executor.Observation{EventID: a.ID, Version: i + 1, Semantics: executor.UsageSnapshot,
				Usage: executor.UsageFields{InputTokens: &in, OutputTokens: &out}})
			s.Finish(a)
		}
		for range w.tools {
			executor.RecordTool(s, req.UsageOwner, req.UsageRole, model, band)
		}
	}
	return res, err
}

func (w *wiringExec) roles(t *testing.T) []string {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, c := range w.calls {
		if !c.sink || c.owner == "" || c.role == "" {
			t.Errorf("вызов без разводки учёта: %+v", c)
		}
		if !slices.Contains(out, c.role) {
			out = append(out, c.role)
		}
	}
	return out
}

func groupRoles(d *UsageDetail) []string {
	var out []string
	for _, g := range d.Groups {
		if !slices.Contains(out, g.Role) {
			out = append(out, g.Role)
		}
	}
	return out
}

func wiringStub() *stubExecutor {
	return &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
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
		return executor.ExecResult{ExitCode: 0, InputTokens: 900, OutputTokens: 60}, nil
	}}
}

// fibe do: планировщик, кандидаты и судья передают приёмник; их группы в отчёте.
func TestRoleWiringThroughDoTask(t *testing.T) {
	w := &wiringExec{inner: wiringStub()}
	spec := plDoSpec(plRepo(t), "u-wiring")
	spec.Config.Modes.Balanced = &config.ModeSettings{Candidates: usageNum(2)}
	rep, err := NewEngine(w, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	roles := w.roles(t)
	for _, want := range []string{"planner", "candidate", "judge"} {
		if !slices.Contains(roles, want) {
			t.Errorf("роль %s не вызвана: %v", want, roles)
		}
	}
	if rep.UsageDetail == nil {
		t.Fatal("в отчёте нет детализации")
	}
	if got := groupRoles(rep.UsageDetail); !slices.Equal(sortedCopy(got), sortedCopy(roles)) {
		t.Errorf("роли групп %v, роли вызовов %v", got, roles)
	}
}

// Ревьюеры-советники передают приёмник: их группы в отчёте.
func TestRoleWiringReviewers(t *testing.T) {
	q := &qcfExec{paid: qcfWrite(qcfGreenPaid)}
	w := &wiringExec{inner: &arvExec{rest: q.Run, review: arvSays}}
	spec := arvSpec(initDemoRepo(t), "u-wiring-rev", "glm", "own")
	spec.Slider = SliderQuality
	rep, err := NewEngine(w, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	roles := w.roles(t)
	if !slices.Contains(roles, "reviewer") {
		t.Fatalf("ревьюер не вызван: %v", roles)
	}
	if rep.UsageDetail == nil || !slices.Contains(groupRoles(rep.UsageDetail), "reviewer") {
		t.Fatalf("группы ревьюеров нет в отчёте: %+v", rep.UsageDetail)
	}
}

// cli-run «Повтор внутри агента»: агент делает три обращения и два исполнения
// инструментов — Calls полосы растёт на один запуск, обращений 3, инструментов 2.
func TestAgentRequestsAndToolsInReport(t *testing.T) {
	w := &wiringExec{inner: wiringStub(), requests: 3, tools: 2}
	spec := plDoSpec(plRepo(t), "u-repeat")
	spec.Config.Modes.Balanced = &config.ModeSettings{Candidates: usageNum(2)}
	rep, err := NewEngine(w, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	launches := 0
	for _, c := range w.calls {
		if !c.paid {
			launches++
		}
	}
	if rep.Usage == nil || rep.Usage.Free.Calls != launches {
		t.Fatalf("Calls бесплатной полосы %+v, запусков %d", rep.Usage, launches)
	}
	found := 0
	for _, g := range rep.UsageDetail.Groups {
		if g.Role != "candidate" {
			continue
		}
		found++
		if g.Calls != 3 || g.Tools != 2 || g.TotalInputTokens != 900 || g.OutputTokens != 60 {
			t.Errorf("группа %s: обращений %d, инструментов %d, токены %d/%d", g.Owner, g.Calls, g.Tools, g.TotalInputTokens, g.OutputTokens)
		}
	}
	if found != 2 {
		t.Fatalf("групп кандидатов %d, нужно 2", found)
	}
	if rep.UsageDetail.Total.Tools != 2*len(w.calls) {
		t.Errorf("инструментов %d, нужно %d", rep.UsageDetail.Total.Tools, 2*len(w.calls))
	}
}

func sortedCopy(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return out
}

// owners — владельцы вызовов роли role.
func (w *wiringExec) owners(role string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []string
	for _, c := range w.calls {
		if c.role == role {
			out = append(out, c.owner)
		}
	}
	return out
}

func groupOf(d *UsageDetail, owner, role string) bool {
	return d != nil && slices.ContainsFunc(d.Groups, func(g executor.UsageGroup) bool { return g.Owner == owner && g.Role == role })
}

// test_author и probe_author передают приёмник; их группы в отчёте.
func TestRoleWiringTestAuthorAndProbes(t *testing.T) {
	w := &wiringExec{inner: &taRecorder{}}
	spec := taSpec(initDemoRepo(t), "u-wiring-ta", SliderBalanced)
	spec.ForceProbes = true
	rep, err := NewEngine(w, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	roles := w.roles(t)
	for _, want := range []string{"test_author", "probe_author", "judge"} {
		if !slices.Contains(roles, want) {
			t.Errorf("роль %s не вызвана: %v", want, roles)
		}
		if rep.UsageDetail == nil || !slices.Contains(groupRoles(rep.UsageDetail), want) {
			t.Errorf("группы %s нет в отчёте", want)
		}
	}
}

// Дожим и судья дожима передают приёмник: группа судьи дожима — своя.
func TestRoleWiringRepairJudge(t *testing.T) {
	var judges int32
	inner := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			if atomic.AddInt32(&judges, 1) == 1 {
				return judgeAnswer("all_incomplete", ""), nil
			}
			return judgeAnswer("winner", "A"), nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}
	w := &wiringExec{inner: inner}
	rep, err := NewEngine(w, uxProber()).RunTask(context.Background(), uxSpec(initDemoRepo(t), "u-wiring-rep"))
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	roles := w.roles(t)
	if !slices.Contains(roles, "repair") {
		t.Fatalf("дожим не вызван: %v", roles)
	}
	if owners := w.owners("judge"); !slices.Contains(owners, "u-wiring-rep-repair") {
		t.Fatalf("судья дожима без разводки: %v", owners)
	}
	if !slices.Contains(groupRoles(rep.UsageDetail), "repair") || !groupOf(rep.UsageDetail, "u-wiring-rep-repair", "judge") {
		t.Fatalf("групп дожима нет в отчёте: %+v", rep.UsageDetail)
	}
}

// Судья fibe select передаёт приёмник; его группа в отчёте select.
func TestRoleWiringSelectJudge(t *testing.T) {
	repoDir := initDemoRepo(t)
	runJudgeUnavailable(t, repoDir, "u-wiring-sel")
	w := &wiringExec{inner: &selectExec{answer: func() executor.ExecResult { return judgeAnswer("winner", "B") }}}
	rep, err := NewEngine(w, uxProber()).SelectTask(context.Background(), selectSpec(repoDir, "u-wiring-sel"))
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if roles := w.roles(t); !slices.Equal(roles, []string{"judge"}) {
		t.Fatalf("роли select: %v", roles)
	}
	if !groupOf(rep.UsageDetail, "u-wiring-sel", "judge") {
		t.Fatalf("группы судьи select нет в отчёте: %+v", rep.UsageDetail)
	}
}
