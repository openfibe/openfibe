package run

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// eventRecorder собирает события без собственной синхронизации и фиксирует пересечение вызовов.
type eventRecorder struct {
	inCall  int32
	overlap atomic.Bool
	events  []Event
}

func (r *eventRecorder) handle(ev Event) {
	if atomic.AddInt32(&r.inCall, 1) != 1 {
		r.overlap.Store(true)
	}
	time.Sleep(2 * time.Millisecond) // расширяем окно, чтобы параллельные вызовы гарантированно пересеклись
	r.events = append(r.events, ev)
	atomic.AddInt32(&r.inCall, -1)
}

func (r *eventRecorder) stages() []Stage {
	var out []Stage
	for _, ev := range r.events {
		if ev.Kind == EventStageStart {
			out = append(out, ev.Stage)
		}
	}
	return out
}

func (r *eventRecorder) stageIndex(t *testing.T, s Stage) int {
	t.Helper()
	for i, ev := range r.events {
		if ev.Kind == EventStageStart && ev.Stage == s {
			return i
		}
	}
	t.Fatalf("нет события начала шага %q", s)
	return -1
}

func TestRunTaskEmitsOrderedProgressEvents(t *testing.T) {
	repoDir := initDemoRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return judgeAnswer("winner", "B"), nil
		}
		time.Sleep(50 * time.Millisecond) // кандидаты работают одновременно
		writeFix(req)
		return executor.ExecResult{ExitCode: 0, Duration: 1500 * time.Millisecond}, nil
	}}

	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "ev-1")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали READY_FOR_REVIEW, получили %s", rep.Status)
	}
	if rec.overlap.Load() {
		t.Fatalf("вызовы обработчика OnEvent не должны пересекаться во времени")
	}

	want := []Stage{StagePreflight, StageSwarm, StageJudge, StageBranch}
	got := rec.stages()
	if len(got) != len(want) {
		t.Fatalf("ожидали шаги %v, получили %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ожидали шаги %v, получили %v", want, got)
		}
	}

	swarmAt := rec.stageIndex(t, StageSwarm)
	judgeAt := rec.stageIndex(t, StageJudge)
	starts := map[int]int{}
	dones := map[int]int{}
	for i, ev := range rec.events {
		switch ev.Kind {
		case EventCandidateStart, EventCandidateDone:
			if i < swarmAt || i > judgeAt {
				t.Fatalf("событие кандидата %+v вне интервала swarm..judge", ev)
			}
			if ev.Lens == "" {
				t.Fatalf("событие кандидата без ракурса: %+v", ev)
			}
			if ev.Kind == EventCandidateStart {
				starts[ev.Index]++
				continue
			}
			dones[ev.Index]++
			if ev.Candidate == nil {
				t.Fatalf("событие итога кандидата без результата: %+v", ev)
			}
			if ev.Candidate.Index != ev.Index || ev.Candidate.Lens != ev.Lens {
				t.Fatalf("номер/ракурс события не совпадают с результатом: %+v / %+v", ev, *ev.Candidate)
			}
			if !ev.Candidate.GatePassed || ev.Candidate.Duration != 1500*time.Millisecond {
				t.Fatalf("итог кандидата должен нести гейт и длительность: %+v", *ev.Candidate)
			}
		}
	}
	for _, idx := range []int{1, 2} {
		if starts[idx] != 1 || dones[idx] != 1 {
			t.Fatalf("ожидали ровно по одному старту и итогу на кандидата c%d: starts=%v dones=%v", idx, starts, dones)
		}
	}
	if len(starts) != 2 || len(dones) != 2 {
		t.Fatalf("лишние события кандидатов: starts=%v dones=%v", starts, dones)
	}

	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusReadyForReview {
		t.Fatalf("последним должно быть task_done со статусом READY_FOR_REVIEW, получили %+v", last)
	}
	for _, ev := range rec.events {
		if ev.Kind == EventTaskDone && ev != last {
			t.Fatalf("task_done должен быть ровно один и последним")
		}
	}

	var prev time.Time
	for i, ev := range rec.events {
		if ev.Time.IsZero() {
			t.Fatalf("событие #%d без времени: %+v", i, ev)
		}
		if ev.Time.Before(prev) {
			t.Fatalf("время событий убывает на #%d: %s < %s", i, ev.Time, prev)
		}
		prev = ev.Time
		if ev.TaskID != "ev-1" {
			t.Fatalf("событие #%d с чужим TaskID %q", i, ev.TaskID)
		}
	}
}

func TestRunTaskEmitsRepairAndEscalateEvents(t *testing.T) {
	repoDir := initDemoRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if req.Mode == executor.ModeReadOnly && req.Profile.Lane == config.LaneFree {
			return executor.ExecResult{ResultText: "замечаний нет"}, nil // критик-консультант
		}
		if req.Mode == executor.ModeImplement && req.Profile.Lane == config.LanePaid {
			_ = os.WriteFile(filepath.Join(req.WorkDir, "calc.go"), []byte("package demo\n\nfunc Add(a, b int) int { return a + b }\n"), 0o644)
			return executor.ExecResult{ExitCode: 0}, nil
		}
		return executor.ExecResult{ExitCode: 0}, nil // локальные попытки оставляют гейт красным
	}}

	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "ev-esc")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), spec)
	if err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if rep.Repair == nil || rep.Escalation == nil || rep.Status != StatusReadyForReview {
		t.Fatalf("ожидали repair(1) и успешную эскалацию: status=%s", rep.Status)
	}

	want := []Stage{StagePreflight, StageSwarm, StageRepair, StageEscalate, StageBranch}
	got := rec.stages()
	if len(got) != len(want) {
		t.Fatalf("ожидали шаги %v, получили %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ожидали шаги %v, получили %v", want, got)
		}
	}

	doneAfter := func(stage Stage, idx int) {
		t.Helper()
		at := rec.stageIndex(t, stage)
		for _, ev := range rec.events[at+1:] {
			if ev.Kind == EventStageStart {
				break
			}
			if ev.Kind == EventCandidateDone && ev.Index == idx && ev.Candidate != nil {
				return
			}
		}
		t.Fatalf("после начала шага %s нет события итога кандидата #%d", stage, idx)
	}
	doneAfter(StageRepair, rep.Repair.Index)
	doneAfter(StageEscalate, rep.Escalation.Index)

	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone || last.Status != StatusReadyForReview {
		t.Fatalf("последним должно быть task_done, получили %+v", last)
	}
}

func TestRunTaskEmitsTaskDoneOnError(t *testing.T) {
	repoDir := initDemoRepo(t)
	exec := &stubExecutor{fn: func(ctx context.Context, req executor.ExecRequest) (executor.ExecResult, error) {
		if isJudgeCall(req) {
			return executor.ExecResult{ExitCode: 0, ResultText: "это не JSON"}, nil
		}
		writeFix(req)
		return executor.ExecResult{ExitCode: 0}, nil
	}}

	rec := &eventRecorder{}
	spec := uxSpec(repoDir, "ev-err")
	spec.OnEvent = rec.handle
	rep, err := NewEngine(exec, uxProber()).RunTask(context.Background(), spec)
	if err == nil {
		t.Fatalf("ожидали ошибку выполнения на некорректном вердикте судьи")
	}
	if len(rec.events) == 0 {
		t.Fatalf("события не получены")
	}
	last := rec.events[len(rec.events)-1]
	if last.Kind != EventTaskDone {
		t.Fatalf("последним должно быть task_done и при ошибке, получили %+v", last)
	}
	if last.Reason == "" {
		t.Fatalf("task_done при ошибке должен нести текст ошибки")
	}
	if rep != nil && last.Status != rep.Status {
		t.Fatalf("статус task_done (%s) должен совпадать со статусом отчёта (%s)", last.Status, rep.Status)
	}
}
