package chat_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/proc"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/sandbox"
)

// add-gui 3.3: прогон роя в фоне, очередь, остановка, итог (design §8, §8.1).

// swmEngine — поддельный fibe do / fibe select: запоминает вызовы, ведёт себя как do/sel.
type swmEngine struct {
	mu      sync.Mutex
	dos     []run.DoSpec
	selects []run.SelectSpec
	do      func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error)
	sel     func(ctx context.Context, spec run.SelectSpec) (*run.RunReport, error)
	// try — проба набора (swarm-unknown-toolchain); nil — зелёная.
	try   func(ctx context.Context, spec run.TrySpec) (run.TryResult, error)
	tries []run.TrySpec
}

func (g *swmEngine) TryToolchain(ctx context.Context, spec run.TrySpec) (run.TryResult, error) {
	g.mu.Lock()
	g.tries = append(g.tries, spec)
	try := g.try
	g.mu.Unlock()
	if try == nil {
		return run.TryResult{Passed: true, Step: run.TryStepCheck, Command: spec.Toolchain.Check}, nil
	}
	return try(ctx, spec)
}

func (g *swmEngine) tried() []run.TrySpec {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]run.TrySpec(nil), g.tries...)
}

func (g *swmEngine) DoTask(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
	g.mu.Lock()
	g.dos = append(g.dos, spec)
	do := g.do
	g.mu.Unlock()
	spec.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StagePlan, TaskID: spec.TaskID})
	for _, a := range []struct{ index, used int }{{1, 10}, {2, 5}, {1, 20}} {
		spec.OnEvent(run.Event{Kind: run.EventAgentProgress, Role: run.RoleCandidate, Index: a.index,
			Progress: &executor.AgentProgress{ContextUsed: a.used}})
	}
	if do == nil {
		return swmHold(ctx, spec)
	}
	return do(ctx, spec)
}

func (g *swmEngine) SelectTask(ctx context.Context, spec run.SelectSpec) (*run.RunReport, error) {
	g.mu.Lock()
	g.selects = append(g.selects, spec)
	sel := g.sel
	g.mu.Unlock()
	return sel(ctx, spec)
}

func (g *swmEngine) calls() []run.DoSpec {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]run.DoSpec(nil), g.dos...)
}

func (g *swmEngine) set(do func(context.Context, run.DoSpec) (*run.RunReport, error)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.do = do
}

// swmHold — прогон, который идёт, пока его не прервут.
func swmHold(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
	<-ctx.Done()
	spec.OnEvent(run.Event{Kind: run.EventTaskDone, Status: run.StatusInterrupted})
	return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusInterrupted, PaidCalls: 1,
		RunDir: filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID)}, nil
}

// swmReady — прогон, давший ветку.
func swmReady(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
	return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusReadyForReview, PaidCalls: 2, PlanPaidCalls: 1,
		Branch: "fibe/" + spec.TaskID, RunDir: filepath.Join(spec.RepoRoot, ".fibe", "runs", spec.TaskID)}, nil
}

// swmGate — прогон, который ждёт release (или прерывания) и кончается как then.
func swmGate(release <-chan struct{}, then func(context.Context, run.DoSpec) (*run.RunReport, error)) func(context.Context, run.DoSpec) (*run.RunReport, error) {
	return func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		select {
		case <-release:
			return then(ctx, spec)
		case <-ctx.Done():
			return swmHold(ctx, spec)
		}
	}
}

// swmNew — диалоговый сервис с поддельным роем; paid — модель диалога платная.
func swmNew(t *testing.T, st *chtStand, paid bool) (*chtEnv, *swmEngine) {
	t.Helper()
	g := &swmEngine{}
	e := chtNew(t, st, func(o *chat.Options) { o.Swarm = g })
	if paid {
		e.load = func(repo string) (*config.Config, error) {
			cfg, err := e.config(repo)
			p := cfg.Profiles["local"]
			p.Lane = config.LanePaid
			cfg.Profiles["local"] = p
			return cfg, err
		}
		e.restart()
	}
	return e, g
}

// swmGone — прогон ушёл из ожидания: в очереди или уже идёт.
func swmGone(s history.RunState) bool { return s == history.RunQueued || s == history.RunRunning }

// swmWaitRun ждёт n-го события прогона runID в состоянии state.
func swmWaitRun(e *chtEnv, id string, runID int64, state history.RunState) history.Run {
	e.t.Helper()
	return *e.wait(id, 1, fmt.Sprintf("прогон %d %s", runID, state), func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == runID && ev.Run.State == state
	}).Run
}

func swmPropose(e *chtEnv, id, task string) history.Run {
	e.t.Helper()
	r, err := e.svc.ProposeSwarm(context.Background(), id, task)
	e.must(err)
	return r
}

// Автозапуск идёт как fibe do, итог приходит бесплатной модели сам.
func TestChatSwarmRunDelivered(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("жду итога"), chtText("итог получен")))
	e, g := swmNew(t, st, false)
	git := swmGit(e)
	head := git("rev-parse", "HEAD")
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	r := swmAutoRun(e, id, 1)
	running := swmWaitRun(e, id, r.ID, history.RunRunning)
	e.wait(id, 1, "событие прогона", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRunProgress && ev.RunID == r.ID && ev.RunEvent.Stage == run.StagePlan
	})
	calls := g.calls()
	if len(calls) != 1 {
		t.Fatalf("вызовов роя: %d", len(calls))
	}
	spec := calls[0]
	if spec.TaskID != running.TaskID || spec.Request != "добавь лимитер" || spec.BaseRef != head || spec.Slider != run.SliderBalanced ||
		spec.RepoRoot != e.root || spec.Config == nil || spec.OnEvent == nil {
		t.Errorf("запуск: %+v", spec)
	}
	if running.RunDir != filepath.Join(e.root, ".fibe", "runs", running.TaskID) || running.StartedAt.IsZero() {
		t.Errorf("идущий прогон: %+v", running)
	}
	state := e.open(id).Swarm
	if p := state.Progress; p == nil || p.Run != r.ID || len(p.Steps) != 1 || len(p.Agents) != 2 ||
		p.Agents[0].Index != 1 || p.Agents[0].Progress.ContextUsed != 20 || p.Agents[1].Index != 2 || !e.svc.SwarmRunning() {
		t.Errorf("ход прогона: %+v", state.Progress)
	}
	close(release)
	done := swmWaitRun(e, id, r.ID, history.RunFinished)
	if done.Status != string(run.StatusReadyForReview) || done.PaidCalls != 3 || done.EndedAt.IsZero() {
		t.Errorf("итог: %+v", done)
	}
	e.ended(id, 2)
	chtContains(t, "итог модели", st.all()[2].last(), fmt.Sprintf("Swarm run %d finished with status READY_FOR_REVIEW", r.ID),
		"fibe/"+running.TaskID, "Paid calls: 3", "not applied")
	if n := strings.Count(st.all()[2].last(), "Swarm run"); n != 1 {
		t.Errorf("итог в сообщении %d раз", n)
	}
	if got := e.open(id); !got.Swarm.Runs[0].Noted || got.Swarm.Progress != nil || e.svc.SwarmRunning() {
		t.Errorf("после итога: %+v", got.Swarm)
	}
}

// Отдельные диалоги работают параллельно и сохраняют свой ход.
func TestChatSwarmQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtText("отвечаю")))
	e, g := swmNew(t, st, true)
	swmGit(e)
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	other := e.create()
	r1 := swmPropose(e, id, "первый")
	e.must(e.svc.ConfirmSwarm(ctx, id, r1.ID))
	swmWaitRun(e, id, r1.ID, history.RunRunning)
	e.must(e.svc.SetSlider(ctx, other, config.ModeQuality))
	r2 := swmPropose(e, other, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, other, r2.ID))
	swmWaitRun(e, other, r2.ID, history.RunRunning)
	if p := e.open(other).Swarm.Progress; p == nil || p.Run != r2.ID {
		t.Errorf("ход чужого прогона: %+v", p)
	}
	// Диалог отвечает, пока рой идёт.
	e.send(id, "привет")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("ход во время прогона: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(g.calls()); n != 2 || swmRuns(e, other)[0].State != history.RunRunning {
		t.Fatalf("второй прогон не запущен: вызовов %d, %+v", n, swmRuns(e, other))
	}
	close(release)
	swmWaitRun(e, id, r1.ID, history.RunFinished)
	swmWaitRun(e, other, r2.ID, history.RunFinished)
	calls := g.calls()
	if len(calls) != 2 || calls[0].Slider != run.SliderBalanced || calls[1].Slider != run.SliderQuality || calls[1].Request != "второй" {
		t.Errorf("порядок и положения: %+v", calls)
	}
}

// Сценарий «Остановка прогона»: идущий кончается INTERRUPTED, ждущий не начинается.
func TestChatSwarmStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	r1 := swmPropose(e, id, "первый")
	r2 := swmPropose(e, id, "второй")
	if err := e.svc.StopSwarm(ctx, id, r1.ID); err == nil {
		t.Error("остановлен неподтверждённый прогон")
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r1.ID))
	swmWaitRun(e, id, r1.ID, history.RunRunning)
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	e.must(e.svc.StopSwarm(ctx, id, r2.ID))
	if got := swmRuns(e, id)[1]; got.State != history.RunInterrupted || got.EndedAt.IsZero() {
		t.Errorf("остановленный в очереди: %+v", got)
	}
	e.must(e.svc.StopSwarm(ctx, id, r1.ID))
	got := swmWaitRun(e, id, r1.ID, history.RunInterrupted)
	if got.Status != string(run.StatusInterrupted) || !strings.Contains(got.RunDir, got.TaskID) {
		t.Errorf("остановленный идущий: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(g.calls()); n != 1 {
		t.Errorf("остановленный в очереди начался: вызовов %d", n)
	}
	if err := e.svc.StopSwarm(ctx, id, r1.ID); err == nil {
		t.Error("остановлен законченный прогон")
	}
}

// При запуске кнопкой ни repair, ни итог не начинают платный ход. Итог уходит со следующим сообщением.
func TestChatSwarmPaidModelWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtText("вижу итог"), chtText("дальше")))
	e, g := swmNew(t, st, true)
	swmGit(e)
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		spec.OnEvent(run.Event{Kind: run.EventStageStart, Stage: run.StageRepair})
		return swmReady(ctx, spec)
	})
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunFinished)
	time.Sleep(200 * time.Millisecond)
	if n := len(st.all()); n != 0 || len(e.open(id).Turns) != 0 || swmRuns(e, id)[0].Noted {
		t.Fatalf("платная модель начала ход: запросов %d", n)
	}
	waiting := swmPropose(e, id, "ещё не решён")
	e.send(id, "что там?")
	e.ended(id, 1)
	chtContains(t, "итог со следующим сообщением", st.all()[0].last(), "что там?", fmt.Sprintf("Swarm run %d finished", r.ID))
	if strings.Contains(st.all()[0].last(), fmt.Sprintf("Swarm run %d ", waiting.ID)) {
		t.Error("в итоги попал неначатый прогон")
	}
	if !swmRuns(e, id)[0].Noted {
		t.Error("итог не отмечен переданным")
	}
	e.send(id, "ещё")
	e.ended(id, 2)
	if strings.Contains(st.all()[1].last(), "Swarm run") {
		t.Error("итог передан дважды")
	}
}

// Сценарий «Коммит до старта»: HEAD сменился, пока прогон ждал очереди.
func TestChatSwarmBaseMovedInQueue(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	git := swmGit(e)
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	r1 := swmPropose(e, id, "первый")
	r2 := swmPropose(e, id, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, id, r1.ID))
	swmWaitRun(e, id, r1.ID, history.RunRunning)
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	e.write("a.go", "package x // сдвиг\n")
	git("commit", "-qam", "сдвиг")
	head := git("rev-parse", "HEAD")
	close(release)
	got := *e.wait(id, 1, "прогон на новой базе", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == r2.ID && ev.Run.State == history.RunProposed && ev.Run.Base == head
	}).Run
	if !got.QueuedAt.IsZero() || got.TaskID != "" || got.Base == r2.Base {
		t.Errorf("прогон после сдвига: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(g.calls()); n != 1 {
		t.Errorf("прогон начался на старой базе: вызовов %d", n)
	}
}

// Сценарии «Закрытие приложения» и «Перезапуск до старта»: идущий прерван,
// ждущий в очереди снова ждёт подтверждения и сам не начинается.
func TestChatSwarmClose(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	id := e.create()
	r1 := swmPropose(e, id, "первый")
	r2 := swmPropose(e, id, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, id, r1.ID))
	swmWaitRun(e, id, r1.ID, history.RunRunning)
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	if !e.svc.SwarmRunning() {
		t.Error("приложение не знает об идущем прогоне")
	}
	e.restart()
	runs := swmRuns(e, id)
	if runs[0].State != history.RunInterrupted || runs[0].Status != string(run.StatusInterrupted) || runs[0].RunDir == "" || runs[0].Noted {
		t.Errorf("прерванный закрытием: %+v", runs[0])
	}
	if runs[1].State != history.RunProposed {
		t.Errorf("ждавший очереди: %+v", runs[1])
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(g.calls()); n != 1 || e.svc.SwarmRunning() {
		t.Errorf("после запуска прогон пошёл сам: вызовов %d", n)
	}
}

// Сценарии «Судья недоступен» и «Отказ до отчёта».
func TestChatSwarmJudgeAndFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusJudgeUnavailable, JudgeUnavailable: "judge: 429", PaidCalls: 4}, nil
	})
	g.sel = func(_ context.Context, spec run.SelectSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusReadyForReview, PaidCalls: 5}, nil
	}
	r := swmPropose(e, id, "почини")
	if err := e.svc.ReselectSwarm(ctx, id, r.ID); err == nil {
		t.Error("повтор выбора у неначатого прогона")
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	got := swmWaitRun(e, id, r.ID, history.RunFinished)
	if got.Status != string(run.StatusJudgeUnavailable) || got.Error != "judge: 429" {
		t.Fatalf("судья недоступен: %+v", got)
	}
	if got.Usage == nil {
		t.Fatal("прогон новой версии без счёта")
	}
	// Прогон, который вела версия приложения без счёта: столбец usage пуст.
	db, err := sql.Open("sqlite", "file:"+e.db+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE runs SET usage = '' WHERE id = ?", r.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	e.must(e.svc.ReselectSwarm(ctx, id, r.ID))
	e.wait(id, 1, "повтор выбора", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == r.ID && ev.Run.State == history.RunFinished && ev.Run.Status == string(run.StatusReadyForReview)
	})
	// Повтор судьи у прогона, который вела версия без счёта, счёта не заводит.
	if again := swmRuns(e, id)[0]; again.Usage != nil {
		t.Errorf("повтор судьи завёл счёт: %+v", again.Usage)
	}
	g.mu.Lock()
	sels := g.selects
	g.mu.Unlock()
	if len(sels) != 1 || sels[0].TaskID != got.TaskID || sels[0].RepoRoot != e.root || len(g.calls()) != 1 {
		t.Errorf("fibe select: %+v", sels)
	}
	if err := e.svc.ReselectSwarm(ctx, id, r.ID); err == nil {
		t.Error("повтор выбора у прогона с победителем")
	}

	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		// Отчёта нет: число платных вызовов карточка берёт из событий paid_call.
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 1})
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 2})
		return nil, errors.New("planner did not produce a valid plan: plan did not pass the validator after 2 paid calls")
	})
	r2 := swmPropose(e, id, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	failed := swmWaitRun(e, id, r2.ID, history.RunFailed)
	if !strings.Contains(failed.Error, "after 2 paid calls") || failed.Status != "" || failed.PaidCalls != 2 {
		t.Errorf("отказ до отчёта: %+v", failed)
	}
}

// Удаление диалога прерывает его прогон; без роя в приложении запуск недоступен.
func TestChatSwarmDeleteAndAbsent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	r := swmPropose(e, id, "первый")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	e.must(e.svc.Delete(ctx, id))
	deadline := time.Now().Add(chtWait)
	for e.svc.SwarmRunning() {
		if time.Now().After(deadline) {
			t.Fatal("прогон удалённого диалога идёт")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n := len(g.calls()); n != 1 {
		t.Errorf("вызовов: %d", n)
	}
	e.mu.Lock()
	deleted := false
	for _, ev := range e.events {
		if ev.SessionID != id {
			continue
		}
		if ev.Kind == chat.EventDeleted {
			deleted = true
		} else if deleted {
			t.Errorf("событие удалённого диалога: %s", ev.Kind)
		}
	}
	e.mu.Unlock()

	bare := chtNew(t, chtNewStand(t, chtSteps()), nil)
	swmGit(bare)
	x := bare.create()
	if why := bare.open(x).Swarm.Unavailable; !strings.Contains(why, "not set up") {
		t.Errorf("без роя: %q", why)
	}
}

// Повтор выбора, ждавший очереди при закрытии, после запуска подтверждается
// заново, и сдвиг HEAD ему не мешает: патчи сохранены.
// Повтор выбора судьи сорвался до вызовов (отчёта и событий нет): известные платные
// вызовы прогона остаются.
func TestChatSwarmReselectFailureKeepsPaidCalls(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	id := e.create()
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusJudgeUnavailable, PaidCalls: 4}, nil
	})
	g.sel = func(context.Context, run.SelectSpec) (*run.RunReport, error) {
		return nil, errors.New("paid call budget is spent")
	}
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunFinished)
	e.must(e.svc.ReselectSwarm(context.Background(), id, r.ID))
	if got := swmWaitRun(e, id, r.ID, history.RunFailed); got.PaidCalls != 4 {
		t.Errorf("платных вызовов после сорванного повтора %d, нужно 4", got.PaidCalls)
	}
}

func TestChatSwarmReselectAfterRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	git := swmGit(e)
	id := e.create()
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusJudgeUnavailable}, nil
	})
	g.sel = func(_ context.Context, spec run.SelectSpec) (*run.RunReport, error) {
		return &run.RunReport{TaskID: spec.TaskID, Status: run.StatusReadyForReview}, nil
	}
	r := swmPropose(e, id, "первый")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunFinished)
	g.set(nil) // следующий прогон идёт, пока его не прервут
	r2 := swmPropose(e, id, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	swmWaitRun(e, id, r2.ID, history.RunRunning)
	e.must(e.svc.ReselectSwarm(ctx, id, r.ID))
	e.restart()
	if got := swmRuns(e, id)[0]; got.State != history.RunProposed || got.TaskID == "" {
		t.Fatalf("повтор после запуска: %+v", got)
	}
	e.write("a.go", "package x // сдвиг\n")
	git("commit", "-qam", "сдвиг")
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	e.wait(id, 1, "повтор выбора", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == r.ID && ev.Run.Status == string(run.StatusReadyForReview)
	})
}

// swmAutoRun проверяет постановку в очередь без остановки хода.
func swmAutoRun(e *chtEnv, id string, n int) history.Run {
	e.t.Helper()
	e.send(id, "сделай лимитер")
	if got := e.ended(id, n); got.State != history.TurnDone {
		e.t.Fatalf("ход: %+v", got)
	}
	state := e.open(id)
	runs := state.Swarm.Runs
	if len(state.Pending) != 0 || len(runs) == 0 {
		e.t.Fatalf("ожидающие карточки: %+v, прогоны: %+v", state.Pending, runs)
	}
	r := runs[len(runs)-1]
	if !r.FromModel || r.Card != 0 || r.QueuedAt.IsZero() {
		e.t.Fatalf("автозапуск: %+v", r)
	}
	return r
}

// Смена HEAD в очереди возвращает автозапуск к ручному подтверждению.
func TestChatSwarmAutoRunBackToProposed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("жду")))
	e, g := swmNew(t, st, true)
	git := swmGit(e)
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	id := e.create()
	busy := swmPropose(e, id, "занимает очередь")
	e.must(e.svc.ConfirmSwarm(ctx, id, busy.ID))
	swmWaitRun(e, id, busy.ID, history.RunRunning)

	// HEAD сдвинулся, пока автозапуск ждал очереди.
	r := swmAutoRun(e, id, 1)
	e.write("a.go", "package x // сдвиг\n")
	git("commit", "-qam", "сдвиг")
	close(release)
	head := git("rev-parse", "HEAD")
	e.wait(id, 1, "прогон на новой базе", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRun && ev.Run.ID == r.ID && ev.Run.State == history.RunProposed && ev.Run.Base == head
	})
	// Перезапуск: подтверждённый снова ждёт, и подтверждение проходит без карточки.
	g.set(nil)
	e.must(e.svc.ConfirmSwarm(ctx, id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	r2 := swmPropose(e, id, "второй")
	e.must(e.svc.ConfirmSwarm(ctx, id, r2.ID))
	e.restart()
	if got := swmRuns(e, id); got[1].State != history.RunInterrupted || got[2].State != history.RunProposed {
		t.Fatalf("после перезапуска: %+v", got)
	}
	e.must(e.svc.RejectSwarm(ctx, id, r2.ID, "не надо"))
}

// В Allow all кнопка ждёт подтверждения. После перезапуска ждёт и автозапуск из очереди.
func TestChatSwarmAutoQueuedRestart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s1", "start_swarm", swmCall)), chtText("жду")))
	e, g := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	e.must(e.svc.SetPermissions(ctx, id, chat.PermAllow))
	busy := swmPropose(e, id, "занимает очередь")
	if busy.FromModel || busy.State != history.RunProposed || len(g.calls()) != 0 {
		t.Fatalf("ручной запуск: %+v", busy)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, busy.ID))
	swmWaitRun(e, id, busy.ID, history.RunRunning)
	auto := swmAutoRun(e, id, 1)
	if auto.State != history.RunQueued {
		t.Fatalf("до перезапуска: %+v", auto)
	}
	e.restart()
	runs := swmRuns(e, id)
	if len(runs) != 2 || runs[1].ID != auto.ID || !runs[1].FromModel || runs[1].State != history.RunProposed ||
		!runs[1].QueuedAt.IsZero() || len(g.calls()) != 1 {
		t.Fatalf("после перезапуска: %+v", runs)
	}
	e.must(e.svc.ConfirmSwarm(ctx, id, auto.ID))
	swmWaitRun(e, id, auto.ID, history.RunRunning)
}

func TestChatSwarmStoppedWithCard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st := chtNewStand(t, chtSteps(chtCalls(chtCall("s2", "start_swarm", stlCall))))
	e, _, _, _ := stlNew(t, st, stlMaven, true, nil)
	id := e.create()
	// Остановка хода с открытой карточкой: прогон остаётся ждать и решается без хода.
	r3 := stlCardRun(e, id, 1)
	e.must(e.svc.Stop(ctx, id))
	e.ended(id, 1)
	requests := len(st.all())
	e.must(e.svc.RejectSwarm(ctx, id, r3.ID, "сам"))
	if got := swmRuns(e, id)[0]; got.State != history.RunRejected {
		t.Errorf("отказ после остановки: %+v", got)
	}
	time.Sleep(100 * time.Millisecond)
	if len(st.all()) != requests {
		t.Error("отказ без карточки начал ход")
	}
}

// add-gui 5.9, спека app-settings «Разрешения и рой»: прогон роя из диалога идёт в
// песочнице, если она включена в настройках приложения; без настройки — на машине.
func TestChatSwarmSandboxSetting(t *testing.T) {
	t.Parallel()
	g := &swmEngine{do: swmReady}
	app := &config.AppSettings{}
	var built []string
	e := chtNew(t, chtNewStand(t, chtSteps()), func(o *chat.Options) {
		o.Swarm = g
		o.App = func() (config.AppSettings, error) {
			if app == nil {
				return config.AppSettings{}, errors.New("load app settings app.yaml: bad")
			}
			return *app, nil
		}
		o.Sandbox = func(_ context.Context, cfg *config.Config) (sandbox.Env, error) {
			built = append(built, cfg.Sandbox.Image)
			if cfg.Sandbox.Image == "" {
				return nil, errors.New("sandbox: container image is not set (sandbox.image)")
			}
			return swmSandbox{}, nil
		}
	})
	e.load = func(repo string) (*config.Config, error) {
		cfg, err := e.config(repo)
		cfg.Sandbox.Image = "golang:1.27"
		return cfg, err
	}
	e.restart()
	swmGit(e)
	id := e.create()
	run1 := swmPropose(e, id, "без песочницы")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, run1.ID))
	swmWaitRun(e, id, run1.ID, history.RunFinished)
	app.SwarmSandbox = true
	run2 := swmPropose(e, id, "в песочнице")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, run2.ID))
	swmWaitRun(e, id, run2.ID, history.RunFinished)
	calls := g.calls()
	if len(calls) != 2 || calls[0].Sandbox != nil || calls[1].Sandbox == nil || strings.Join(built, ",") != "golang:1.27" {
		t.Fatalf("песочница: %+v, собрана для %v", calls, built)
	}
	// Песочницу не собрать — прогон не начинается и называет причину.
	e.load = nil
	e.restart()
	run3 := swmPropose(e, id, "без образа")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, run3.ID))
	got := swmWaitRun(e, id, run3.ID, history.RunFailed)
	if !strings.Contains(got.Error, "sandbox.image") || len(g.calls()) != 2 {
		t.Errorf("без образа: %+v", got)
	}
	// Битый app.yaml: включена ли песочница, неизвестно — прогон не начинается.
	app = nil
	run4 := swmPropose(e, id, "битые настройки")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, run4.ID))
	got = swmWaitRun(e, id, run4.ID, history.RunFailed)
	if !strings.Contains(got.Error, "app.yaml") || len(g.calls()) != 2 {
		t.Errorf("битые настройки: %+v", got)
	}
}

// swmUsage — событие счёта прогона.
func swmUsage(u run.Usage) run.Event { return run.Event{Kind: run.EventRunUsage, Usage: u} }

// swmWaitProgress ждёт события run_usage идущего прогона.
func swmWaitProgress(e *chtEnv, id string, runID int64) run.Event {
	e.t.Helper()
	return *e.wait(id, 1, "событие счёта прогона", func(ev chat.Event) bool {
		return ev.Kind == chat.EventRunProgress && ev.RunID == runID && ev.RunEvent != nil && ev.RunEvent.Kind == run.EventRunUsage
	}).RunEvent
}

// Сценарий «Счёт переживает перезапуск»: прогон закончился со счётом, приложение
// запущено заново — у прогона тот же счёт вызовов и токенов.
func TestChatSwarmRunUsageSurvivesRestart(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	want := run.Usage{Paid: run.Spend{Calls: 5, InputTokens: 1000, OutputTokens: 100}, Free: run.Spend{Calls: 4, InputTokens: 300, OutputTokens: 30}}
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		spec.OnEvent(swmUsage(want))
		return swmReady(context.Background(), spec)
	})
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunFinished)
	e.restart()
	got := swmRuns(e, id)[0]
	if got.Usage == nil || *got.Usage != swmUsageOf(want) {
		t.Fatalf("после перезапуска: %+v", got.Usage)
	}
}

// Сценарий «Отказ до отчёта»: планировщик потратил два платных вызова и не дал
// годного плана — у прогона сохранены вызовы и токены планировщика.
func TestChatSwarmRunUsageBeforeReport(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	g.set(func(_ context.Context, spec run.DoSpec) (*run.RunReport, error) {
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 1})
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 2})
		spec.OnEvent(swmUsage(run.Usage{Paid: run.Spend{Calls: 2, InputTokens: 500, OutputTokens: 20}}))
		return nil, errors.New("planner did not produce a valid plan: plan did not pass the validator after 2 paid calls")
	})
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	failed := swmWaitRun(e, id, r.ID, history.RunFailed)
	if failed.PaidCalls != 2 {
		t.Fatalf("отказ: %+v", failed)
	}
	want := history.RunUsage{Paid: history.Spend{Calls: 2, InputTokens: 500, OutputTokens: 20}}
	if failed.Usage == nil || *failed.Usage != want {
		t.Errorf("счёт отказа: %+v", failed.Usage)
	}
}

// Сценарий «Приложение оборвалось»: прогон сообщал два платных вызова, приложение
// завершилось посреди прогона — прогон прерван, счёт сохранён до обрыва.
func TestChatSwarmRunUsageOnCrash(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 1})
		spec.OnEvent(run.Event{Kind: run.EventPaidCall, PaidCalls: 2})
		spec.OnEvent(swmUsage(run.Usage{Paid: run.Spend{Calls: 2, InputTokens: 500, OutputTokens: 20}}))
		return swmHold(ctx, spec)
	})
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	swmWaitProgress(e, id, r.ID)
	e.restart()
	got := swmRuns(e, id)[0]
	if got.State != history.RunInterrupted {
		t.Fatalf("после обрыва: %+v", got)
	}
	want := history.RunUsage{Paid: history.Spend{Calls: 2, InputTokens: 500, OutputTokens: 20}}
	if got.Usage == nil || *got.Usage != want {
		t.Errorf("счёт обрыва: %+v", got.Usage)
	}
}

// Сценарий «Остановка до первого вызова»: пользователь остановил прогон до
// первого вызова модели — у прогона нулевой счёт.
func TestChatSwarmRunUsageZeroOnEarlyStop(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	g.set(swmHold)
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	swmWaitRun(e, id, r.ID, history.RunRunning)
	e.must(e.svc.StopSwarm(context.Background(), id, r.ID))
	got := swmWaitRun(e, id, r.ID, history.RunInterrupted)
	if got.Usage == nil || *got.Usage != (history.RunUsage{}) {
		t.Fatalf("остановленный до вызова: %+v", got.Usage)
	}
}

// swmUsageOf — тот же счёт в типе хранилища.
func swmUsageOf(u run.Usage) history.RunUsage {
	return history.RunUsage{Paid: history.Spend{Calls: u.Paid.Calls, InputTokens: u.Paid.InputTokens, OutputTokens: u.Paid.OutputTokens},
		Free: history.Spend{Calls: u.Free.Calls, InputTokens: u.Free.InputTokens, OutputTokens: u.Free.OutputTokens}}
}

// swmSandbox — поддельная песочница.
type swmSandbox struct{}

func (swmSandbox) Run(context.Context, string, string, ...string) (proc.Result, error) {
	return proc.Result{}, nil
}
func (swmSandbox) Check(context.Context) error { return nil }
func (swmSandbox) Info() sandbox.Info          { return sandbox.Info{Runtime: "docker", Image: "fake"} }

func TestChatSwarmParallelProjects(t *testing.T) {
	ctx := t.Context()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	a := e.create()
	other := &chtEnv{root: t.TempDir(), t: t}
	swmGit(other)
	x, err := e.svc.Create(ctx, other.root)
	e.must(err)
	b := x.ID
	gate := make(chan struct{})
	started := make(chan string, 3)
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		session := scheduler.From(ctx)
		tr := session.Transport(config.Profile{Kind: config.KindLocalStand, BaseURL: "http://shared"}, "candidate", nil).(scheduler.Transport)
		release, err := tr.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		release()
		started <- spec.Request
		return swmGate(gate, swmReady)(ctx, spec)
	})
	first := swmPropose(e, a, "first")
	second := swmPropose(e, a, "second")
	third := swmPropose(e, b, "third")
	e.must(e.svc.ConfirmSwarm(ctx, a, first.ID))
	if <-started != "first" {
		t.Fatal("first run missing")
	}
	e.must(e.svc.ConfirmSwarm(ctx, a, second.ID))
	e.must(e.svc.ConfirmSwarm(ctx, b, third.ID))
	if <-started != "third" {
		t.Fatal("blocked project overtook its predecessor")
	}
	e.must(e.svc.StopSwarm(ctx, b, third.ID))
	swmWaitRun(e, b, third.ID, history.RunInterrupted)
	if runs := swmRuns(e, a); runs[0].State != history.RunRunning || runs[1].State != history.RunQueued {
		t.Fatalf("%+v", runs)
	}
	close(gate)
	if <-started != "second" {
		t.Fatal("second run missing")
	}
	swmWaitRun(e, a, second.ID, history.RunFinished)
	if len(g.calls()) != 3 {
		t.Fatal("duplicate start")
	}
}

func TestChatSwarmCloseAll(t *testing.T) {
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	ids := []string{e.create(), e.create()}
	for _, id := range ids {
		r := swmPropose(e, id, "parallel close")
		e.must(e.svc.ConfirmSwarm(t.Context(), id, r.ID))
		swmWaitRun(e, id, r.ID, history.RunRunning)
	}
	e.restart()
	for _, id := range ids {
		runs := swmRuns(e, id)
		if len(runs) != 1 || runs[0].State != history.RunInterrupted {
			t.Fatalf("%s: %+v", id, runs)
		}
	}
	if len(g.calls()) != 2 || e.svc.SwarmRunning() {
		t.Fatal("unexpected restart")
	}
}

func TestChatSwarmCommandQueueScope(t *testing.T) {
	e, g := swmNew(t, chtNewStand(t, chtSteps()), true)
	swmGit(e)
	other := &chtEnv{root: t.TempDir(), t: t}
	swmGit(other)
	x, err := e.svc.Create(t.Context(), other.root)
	e.must(err)
	seen := make(chan *executor.Queue, 3)
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		seen <- executor.ProjectQueue(ctx)
		return swmHold(ctx, spec)
	})
	var first *executor.Queue
	for i, id := range []string{e.create(), e.create(), x.ID} {
		r := swmPropose(e, id, "serial")
		e.must(e.svc.ConfirmSwarm(t.Context(), id, r.ID))
		q := <-seen
		if i == 0 {
			first = q
		}
		if q == nil || (q == first) != (i < 2) {
			t.Fatal("wrong project queue", i)
		}
	}
}
