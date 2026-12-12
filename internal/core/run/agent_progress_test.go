package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// add-gui 3.1: событие хода агента прогона (spec cli-run «Событие хода агента прогона»).

// apReport — как native: ответ модели, затем начало инструмента.
func apReport(req executor.ExecRequest, target string) {
	if req.OnProgress == nil {
		return
	}
	req.OnProgress(executor.AgentProgress{ContextUsed: 1200, Window: 8000, InputTokens: 1000, OutputTokens: 200, Condensations: 1})
	req.OnProgress(executor.AgentProgress{Tool: "edit_file", Target: target})
}

// Роли, номера и ракурсы: события агента — между стартом и итогом своего
// кандидата (у test_author — после начала шага), с токенами, окном и путём.
func TestRunAgentProgressEvents(t *testing.T) {
	repoDir := initDemoRepo(t)
	// test_author пишет красный тест, кандидаты, repair и эскалация — ничего:
	// прогон проходит все четыре роли.
	rec := &taRecorder{
		ta: func(_ context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
			apReport(req, taTestFile)
			_ = os.WriteFile(filepath.Join(req.WorkDir, taTestFile), []byte(taRedTest), 0o644)
			return executor.ExecResult{}, nil
		},
		cand: func(req executor.ExecRequest) { apReport(req, "calc.go") },
	}
	r := &eventRecorder{}
	spec := taSpec(repoDir, "ap", SliderBalanced)
	spec.OnEvent = r.handle
	rep, err := NewEngine(rec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Repair == nil || !rep.Escalated || r.overlap.Load() {
		t.Fatalf("repair=%v escalated=%v overlap=%v", rep.Repair != nil, rep.Escalated, r.overlap.Load())
	}

	// open — роль, которой сейчас разрешены события агента, по номеру.
	type key struct {
		role  AgentRole
		index int
	}
	open := map[key]swarm.Lens{}
	seen := map[key][2]bool{} // ответ модели, инструмент
	role := AgentRole("")
	for _, ev := range r.events {
		switch ev.Kind {
		case EventStageStart:
			switch ev.Stage {
			case StageTestAuthor:
				role = RoleTestAuthor
				open[key{RoleTestAuthor, 1}] = ""
			case StageSwarm:
				role = RoleCandidate
				delete(open, key{RoleTestAuthor, 1})
			case StageRepair:
				role = RoleRepair
				open[key{RoleRepair, rep.Repair.Index}] = rep.Repair.Lens
			case StageEscalate:
				role = RoleEscalate
				open[key{RoleEscalate, rep.Escalation.Index}] = rep.Escalation.Lens
			}
		case EventCandidateStart:
			open[key{role, ev.Index}] = ev.Lens
		case EventCandidateDone:
			delete(open, key{role, ev.Index})
		case EventAgentProgress:
			k := key{ev.Role, ev.Index}
			lens, ok := open[k]
			if !ok || ev.Lens != lens || ev.Progress == nil {
				t.Fatalf("событие агента вне своего агента: %+v (открыты %v)", ev, open)
			}
			s := seen[k]
			p := ev.Progress
			switch {
			case p.Tool == "" && p.ContextUsed == 1200 && p.Window == 8000 && p.InputTokens == 1000 && p.OutputTokens == 200 && p.Condensations == 1:
				s[0] = true
			case p.Tool == "edit_file" && (p.Target == "calc.go" || (ev.Role == RoleTestAuthor && p.Target == taTestFile)):
				s[1] = true
			default:
				t.Fatalf("событие: %+v", *p)
			}
			seen[k] = s
		}
	}
	want := []key{{RoleTestAuthor, 1}, {RoleCandidate, 1}, {RoleCandidate, 2}, {RoleRepair, rep.Repair.Index}, {RoleEscalate, rep.Escalation.Index}}
	for _, k := range want {
		if s := seen[k]; !s[0] || !s[1] {
			t.Errorf("%v: ответ модели %v, инструмент %v", k, s[0], s[1])
		}
	}
	if len(seen) != len(want) {
		t.Errorf("агенты с событиями: %v", seen)
	}
}

// Исполнитель без данных о ходе (cli) не порождает событий агента, а прежние
// события не меняются.
func TestRunAgentProgressCLI(t *testing.T) {
	repoDir := initDemoRepo(t)
	r := &eventRecorder{}
	spec := uxSpec(repoDir, "ap-cli")
	spec.OnEvent = r.handle
	if _, err := NewEngine(winnerExec(), uxProber()).RunTask(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	for _, ev := range r.events {
		if ev.Kind == EventAgentProgress {
			t.Fatalf("событие агента: %+v", ev)
		}
	}
}
