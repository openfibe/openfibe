package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// agent-models, спека cli-run «Типизированные события прогресса прогона»: старт называет
// модель и платность, после ответа агента шага — его токены.

const amLocal = "qwen/qwen4-35b-a3b" // модель со стенда, а не из профиля

// amStarts — модель и платность каждого старта; шаг без агента модели не называет.
func amStarts(t *testing.T, rec *eventRecorder, paid string) map[Stage]int {
	t.Helper()
	seen := map[Stage]int{}
	for _, ev := range rec.events {
		model, lane := "", false
		switch {
		case ev.Kind == EventCandidateStart:
			model = amLocal
			seen["candidate"]++
		case ev.Kind != EventStageStart:
			continue
		case ev.Stage == StagePlan || ev.Stage == StageJudge || ev.Stage == StageEscalate || ev.Stage == StageProbes:
			model, lane = paid, true
		case ev.Stage == StageTestAuthor || ev.Stage == StageRepair:
			model = amLocal
		}
		if ev.Kind == EventStageStart {
			seen[ev.Stage]++
		}
		if ev.Model != model || ev.Paid != lane {
			t.Errorf("%s %s: модель %q, платная %v; ожидали %q, %v", ev.Kind, ev.Stage, ev.Model, ev.Paid, model, lane)
		}
	}
	return seen
}

func amUsage(rec *eventRecorder, s Stage) [][2]int {
	var out [][2]int
	for _, ev := range rec.events {
		if ev.Kind == EventStageUsage && ev.Stage == s {
			out = append(out, [2]int{ev.InputTokens, ev.OutputTokens})
		}
	}
	return out
}

// Сценарии «Старт называет модель», «Токены шага», «Токены неизвестны».
func TestAgentModelEventsDo(t *testing.T) {
	first, second := plInvalid(), plAnswer(plPlan())
	first.InputTokens, first.OutputTokens = 100, 10
	second.InputTokens, second.OutputTokens = 100, 10
	rec := &eventRecorder{}
	spec := plDoSpec(plRepo(t), "am-do")
	paid := spec.Config.Profiles["claude-sonnet"]
	paid.Model = "sonnet"
	spec.Config.Profiles["claude-sonnet"] = paid
	spec.OnEvent = rec.handle
	if _, err := NewEngine(&plExec{answers: answers(first, second)}, uxProber()).DoTask(context.Background(), spec); err != nil {
		t.Fatalf("DoTask: %v", err)
	}
	seen := amStarts(t, rec, "sonnet")
	if seen[StagePlan] != 1 || seen[StageJudge] != 1 || seen["candidate"] != 3 {
		t.Fatalf("старты: %v", seen)
	}
	if got := amUsage(rec, StagePlan); len(got) == 0 || got[len(got)-1] != [2]int{200, 20} {
		t.Errorf("токены плана: %v", got)
	}
	if got := amUsage(rec, StageJudge); got != nil {
		t.Errorf("судья токенов не вернул, а событие есть: %v", got)
	}
}

// Автор тестов, дожим и эскалация; профиль без модели называется своим именем.
func TestAgentModelEventsAllRoles(t *testing.T) {
	rec := &eventRecorder{}
	spec := taSpec(initDemoRepo(t), "am-roles", SliderBalanced)
	paid := spec.Config.Profiles["claude-sonnet"]
	paid.Model = ""
	spec.Config.Profiles["claude-sonnet"] = paid
	spec.OnEvent = rec.handle
	ex := &taRecorder{cand: func(executor.ExecRequest) {}}
	rep, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec)
	if err != nil || rep.Repair == nil || !rep.Escalated {
		t.Fatalf("RunTask: %v, %+v", err, rep)
	}
	seen := amStarts(t, rec, "claude-sonnet")
	for _, s := range []Stage{StageTestAuthor, StageRepair, StageEscalate} {
		if seen[s] != 1 {
			t.Errorf("шаг %s: %d стартов", s, seen[s])
		}
	}
	if got := amUsage(rec, StageTestAuthor); len(got) != 1 || got[0] != [2]int{1000, 77} {
		t.Errorf("токены автора тестов: %v", got)
	}
}

// Судья и автор зондов: токены ответа; платный кандидат роя называет свою модель.
func TestAgentModelEventsPaidRoles(t *testing.T) {
	ex := &stubExecutor{fn: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		switch {
		case isJudgeCall(req):
			r := judgeAnswer("winner", "A")
			r.InputTokens, r.OutputTokens = 500, 40
			return r, nil
		case isProbeCall(req):
			_ = os.WriteFile(filepath.Join(req.WorkDir, "am_probe_test.go"), []byte("package demo\n\nimport \"testing\"\n\nfunc TestAmProbe(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n"), 0o644)
			return executor.ExecResult{InputTokens: 300, OutputTokens: 30}, nil
		}
		writeFix(req)
		return executor.ExecResult{}, nil
	}}
	rec := &eventRecorder{}
	spec := uxSpec(initDemoRepo(t), "am-paid")
	spec.Slider = SliderQuality
	spec.OnEvent = rec.handle
	if _, err := NewEngine(ex, uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	paid := 0
	for _, ev := range rec.events {
		if ev.Kind == EventCandidateStart && ev.Paid {
			paid++
			if want := spec.Config.Profiles["claude-sonnet"]; ev.Model != want.Model || want.Lane != config.LanePaid {
				t.Errorf("платный кандидат: %q", ev.Model)
			}
		}
	}
	if paid != 1 {
		t.Errorf("платных кандидатов %d", paid)
	}
	if got := amUsage(rec, StageJudge); len(got) != 1 || got[0] != [2]int{500, 40} {
		t.Errorf("токены судьи: %v", got)
	}
	if got := amUsage(rec, StageProbes); len(got) != 1 || got[0] != [2]int{300, 30} {
		t.Errorf("токены автора зондов: %v", got)
	}
}
