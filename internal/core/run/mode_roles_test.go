package run

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/planner"
)

// codex-subscription 3.2: судья и планировщик на своих профилях (design §8, run-modes).

// roleGPT — профиль codex_sub семейства gpt: судья и планировщик на подписке.
func roleGPT() config.Profile {
	return config.Profile{Name: "gpt", Kind: config.KindCodexSub, Family: "gpt", Lane: config.LanePaid, Model: "gpt-5"}
}

// roleRec — профиль по ролям: кто из профилей вызван каждой ролью; запросы идут дальше.
type roleRec struct {
	mu    sync.Mutex
	by    map[string][]string
	inner executor.Executor
}

func newRoleRec(inner executor.Executor) *roleRec {
	return &roleRec{by: map[string][]string{}, inner: inner}
}

func roleLabel(req executor.ExecRequest) string {
	switch {
	case req.JSONSchema == planner.JSONSchema:
		return "planner"
	case isJudgeCall(req):
		return "judge"
	case isProbeCall(req):
		return "probe"
	case isPaidImplCall(req):
		return "paid"
	default:
		return "free"
	}
}

func (r *roleRec) Run(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
	r.mu.Lock()
	r.by[roleLabel(req)] = append(r.by[roleLabel(req)], req.Profile.Name)
	r.mu.Unlock()
	return r.inner.Run(ctx, req)
}

func (r *roleRec) names(role string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.by[role]...)
}

func (r *roleRec) onlyName(role string) string {
	names := r.names(role)
	if len(names) != 1 {
		return ""
	}
	return names[0]
}

func roleCfg(t *testing.T, modes config.Modes) *config.Config {
	t.Helper()
	cfg := mdConfig(modes)
	cfg.Profiles["gpt"] = roleGPT()
	return cfg
}

const roleRepairGreen = "package demo\n\nfunc Add(a, b int) int { return a + b }\n"

const roleRepairWinner = `{"verdict":"winner","winner":"A","candidates":[{"id":"A","status":"complete","defects":[]}],"summary":"ок"}`

// Сценарий «GPT судит, Claude пишет»: судья (в том числе судья repair) — gpt,
// автор зондов и платный кандидат — claude-opus; событие судьи называет профиль судьи.
func TestModeRolesGptJudgeClaudePaid(t *testing.T) {
	t.Parallel()
	cfg := roleCfg(t, config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus", Judge: "gpt"}})
	e := &qcfExec{
		local:  writeFix,
		paid:   qcfWrite(qcfRedPaid),
		repair: qcfWrite(roleRepairGreen),
		probe:  qcfWriteProbe,
		judge: func(call int) executor.ExecResult {
			if call == 1 {
				return judgeAnswer("all_incomplete", "")
			}
			return executor.ExecResult{StructuredOutput: []byte(roleRepairWinner)}
		},
	}
	rec := newRoleRec(e)
	events := &eventRecorder{}
	spec := uxSpec(initDemoRepo(t), "roles-gptjudge")
	spec.Slider = SliderQuality
	spec.Config = cfg
	spec.OnEvent = events.handle
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW после судьи repair, получили %s (%s)", rep.Status, rep.Error)
	}
	if judge := rec.names("judge"); len(judge) != 2 || judge[0] != "gpt" || judge[1] != "gpt" {
		t.Fatalf("судья роя и repair должны работать на gpt: %v", judge)
	}
	if probe := rec.onlyName("probe"); probe != "claude-opus" {
		t.Fatalf("автор зондов остаётся на платном профиле: %q", probe)
	}
	for _, p := range rec.names("paid") {
		if p != "claude-opus" {
			t.Fatalf("платный кандидат остаётся на платном профиле: %v", rec.names("paid"))
		}
	}
	if len(rec.names("paid")) == 0 {
		t.Fatalf("платный кандидат должен быть вызван: %v", rec.names("paid"))
	}
	for _, ev := range events.events {
		if ev.Kind == EventStageStart && ev.Stage == StageJudge && ev.Model != "gpt-5" {
			t.Fatalf("событие судьи называет %q, а не профиль судьи gpt-5", ev.Model)
		}
	}
	m := readReportMap(t, rep.RunDir)
	mode, _ := m["mode"].(map[string]any)
	if mode["judge"] != "gpt" {
		t.Fatalf("mode в report.json без судьи gpt: %v", m["mode"])
	}
}

// Сценарий «Планировщик у cheap»: планировщик режима cheap работает на gpt,
// других платных вызовов у cheap нет.
func TestModeRolesCheapPlanner(t *testing.T) {
	cfg := roleCfg(t, config.Modes{Cheap: &config.ModeSettings{Planner: "gpt"}})
	pe := &plExec{answers: answers(plAnswer(plPlan()))}
	rec := newRoleRec(pe)
	spec := plDoSpec(plRepo(t), "roles-cheap")
	spec.Slider = SliderCheap
	spec.Config = cfg
	if _, err := NewEngine(rec, uxProber()).DoTask(context.Background(), spec); err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if planner := rec.onlyName("planner"); planner != "gpt" {
		t.Fatalf("планировщик cheap должен работать на gpt: %v", rec.names("planner"))
	}
	if paid := rec.names("paid"); len(paid) != 0 {
		t.Fatalf("у cheap нет других платных вызовов: %v", paid)
	}
}

// Сценарий «Роль без отдельного профиля»: planner не задан — планировщик на
// платном профиле режима; судья при этом на своём gpt.
func TestModeRolesPlannerFallsBackToPaid(t *testing.T) {
	cfg := roleCfg(t, config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus", Judge: "gpt"}})
	pe := &plExec{answers: answers(plAnswer(plPlan()))}
	rec := newRoleRec(pe)
	spec := plDoSpec(plRepo(t), "roles-fallback")
	spec.Slider = SliderQuality
	spec.Config = cfg
	rep, err := NewEngine(rec, uxProber()).DoTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	if planner := rec.onlyName("planner"); planner != "claude-opus" {
		t.Fatalf("планировщик без planner работает на платном профиле: %v", rec.names("planner"))
	}
	if judge := rec.onlyName("judge"); judge != "gpt" {
		t.Fatalf("судья на своём профиле: %v", rec.names("judge"))
	}
	if rep.Mode == nil || rep.Mode.Judge != "gpt" || rep.Mode.Planner != "" {
		t.Fatalf("mode в отчёте: %+v", rep.Mode)
	}
}

// Сценарий «Судья другого семейства, чем платный кандидат»: платный — claude,
// судья — gpt; платный патч судье не передаётся, отбор по семейству автора не меняется.
func TestModeRolesJudgeDifferentFamilyThanPaid(t *testing.T) {
	t.Parallel()
	cfg := roleCfg(t, config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus", Judge: "gpt"}})
	e := &qcfExec{local: writeFix, paid: qcfWrite(qcfGreenPaid), judge: qcfJudge("winner", "B")}
	rec := newRoleRec(e)
	spec := uxSpec(initDemoRepo(t), "roles-crossfam")
	spec.Slider = SliderQuality
	spec.Config = cfg
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(e.judgePrompts) != 1 {
		t.Fatalf("ожидали 1 вызов судьи, получили %d", len(e.judgePrompts))
	}
	p := e.judgePrompts[0]
	if strings.Contains(p, "Candidate C") || strings.Contains(p, qcfPaidMark) {
		t.Fatalf("судья не должен видеть платный патч:\n%s", p)
	}
	if judge := rec.onlyName("judge"); judge != "gpt" {
		t.Fatalf("судья должен работать на gpt: %v", rec.names("judge"))
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 2 || rep.AuthorFamily != "qwen" {
		t.Fatalf("ожидали локального победителя #2, получили %s #%d %q", rep.Status, rep.WinnerIndex, rep.AuthorFamily)
	}
}

// fibe select: судья — профиль judge режима прогона (сценарий «Повторный выбор»).
func TestModeRolesSelectJudgeProfile(t *testing.T) {
	t.Parallel()
	repoDir := initDemoRepo(t)
	id := "roles-select"
	runJudgeUnavailable(t, repoDir, id)
	// Отчёт того же прогона, но в режиме quality (судья gpt).
	runDir := repoDir + "/.fibe/runs/" + id
	m := readReportMap(t, runDir)
	m["slider"] = string(SliderQuality)
	writeReportMap(t, runDir, m)
	cfg := roleCfg(t, config.Modes{Quality: &config.ModeSettings{Paid: "claude-opus", Judge: "gpt"}})
	se := &selectExec{answer: winnerB}
	rec := newRoleRec(se)
	sspec := selectSpec(repoDir, id)
	sspec.Config = cfg
	rep, err := NewEngine(rec, uxProber()).SelectTask(context.Background(), sspec)
	if err != nil {
		t.Fatalf("SelectTask: %v", err)
	}
	if judge := rec.onlyName("judge"); judge != "gpt" {
		t.Fatalf("судья fibe select должен быть на gpt: %v", rec.names("judge"))
	}
	if rep.Status != StatusReadyForReview || rep.WinnerIndex != 2 {
		t.Fatalf("ожидали победителя #2, получили %s #%d", rep.Status, rep.WinnerIndex)
	}
}
