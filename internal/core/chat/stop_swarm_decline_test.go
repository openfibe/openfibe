package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// waitStopSwarmCard ждёт карточку вопроса stop_swarm, не дожидаясь тайм-аута
// событий: если ход уже кончился без карточки, тест падает сразу.
func waitStopSwarmCard(t *testing.T, e *chtEnv, id string) history.Pending {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		state := e.open(id)
		if len(state.Pending) > 0 {
			return state.Pending[0]
		}
		if len(state.Turns) > 0 {
			if last := state.Turns[len(state.Turns)-1]; last.State != history.TurnRunning {
				t.Fatalf("stop_swarm: no question card, turn %s ended; transcript:\n%s", last.State, e.transcript(id))
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("stop_swarm: no question card; transcript:\n%s", e.transcript(id))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// stopSwarmCard проверяет карточку stop_swarm: её вид, идентификатор хода,
// номер прогона, текст вопроса и порядок вариантов.
func stopSwarmCard(t *testing.T, p history.Pending, runID int64, question string, labels ...string) chat.QuestionCard {
	t.Helper()
	if p.Kind != history.PendingQuestion {
		t.Fatalf("card kind: %s, want %s", p.Kind, history.PendingQuestion)
	}
	var c chat.QuestionCard
	if err := json.Unmarshal(p.Payload, &c); err != nil {
		t.Fatalf("card payload: %v", err)
	}
	if c.ToolUseID != "q" || c.StopRun != runID || len(c.Questions) != 1 {
		t.Fatalf("card: %+v, want tool use q and stop run %d", c, runID)
	}
	q := c.Questions[0]
	if q.Kind != chat.QuestionSingle || q.Question != question {
		t.Fatalf("question: %+v, want single %q", q, question)
	}
	if len(q.Options) != len(labels) {
		t.Fatalf("options: %+v, want %v", q.Options, labels)
	}
	for i, label := range labels {
		if q.Options[i].Label != label {
			t.Fatalf("option %d: %q, want %q", i, q.Options[i].Label, label)
		}
	}
	return c
}

// stopSwarmRun находит прогон по номеру среди прогонов диалога.
func stopSwarmRun(t *testing.T, e *chtEnv, id string, runID int64) history.Run {
	t.Helper()
	for _, r := range swmRuns(e, id) {
		if r.ID == runID {
			return r
		}
	}
	t.Fatalf("run %d not found in %v", runID, swmRuns(e, id))
	return history.Run{}
}

// Сценарий «Отказ от предложенного прогона»: третий прогон ждёт
// подтверждения, карточка предлагает отклонить его, ответ отклоняет прогон.
func TestStopSwarmDeclinesProposedRun(t *testing.T) {
	t.Parallel()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, _ := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	swmPropose(e, id, "first run")
	swmPropose(e, id, "second run")
	x := swmPropose(e, id, "proposed run")
	if x.ID != 3 || x.State != history.RunProposed {
		t.Fatalf("proposed run: %+v, want id 3 in state proposed", x)
	}
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	stopSwarmCard(t, p, 3, "Decline proposed swarm run 3?", "Decline run 3", "Keep it")
	e.must(e.svc.Answer(context.Background(), id, p.ID, []chat.Answer{{Selected: []int{0}}}))
	e.ended(id, 1)
	if got := swmWaitRun(e, id, 3, history.RunRejected); got.State != history.RunRejected {
		t.Fatalf("run after decline: %+v, want rejected", got)
	}
	if got := stopSwarmRun(t, e, id, 3); got.State != history.RunRejected {
		t.Fatalf("stored run after decline: %+v, want rejected", got)
	}
	if !strings.Contains(e.transcript(id), `"content":"declined"`) {
		t.Fatalf("tool result is not declined:\n%s", e.transcript(id))
	}
}

// Сценарий «Предложенный прогон оставить»: ответ «Keep it» не отклоняет
// прогон, а результат начинается с отказа пользователя.
func TestStopSwarmProposedKeepIt(t *testing.T) {
	t.Parallel()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, _ := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	x := swmPropose(e, id, "proposed run")
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	stopSwarmCard(t, p, n,
		fmt.Sprintf("Decline proposed swarm run %d?", n), fmt.Sprintf("Decline run %d", n), "Keep it")
	e.must(e.svc.Answer(context.Background(), id, p.ID, []chat.Answer{{Selected: []int{1}}}))
	e.ended(id, 1)
	if got := stopSwarmRun(t, e, id, n); got.State != history.RunProposed {
		t.Fatalf("run after keep it: %+v, want proposed", got)
	}
	transcript := e.transcript(id)
	if !strings.Contains(transcript, `"content":"the user declined: `) ||
		!strings.Contains(transcript, `\"selected\":[\"Keep it\"]`) ||
		strings.Contains(transcript, `"content":"declined"`) {
		t.Fatalf("tool result is not a decline of the answer:\n%s", transcript)
	}
}

// Сценарий «Завершённый прогон»: stop_swarm не показывает карточку, а
// возвращает ошибку о состоянии прогона.
func TestStopSwarmFinishedRun(t *testing.T) {
	t.Parallel()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, g := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	g.set(swmReady)
	x := swmPropose(e, id, "finished run")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, x.ID))
	swmWaitRun(e, id, x.ID, history.RunFinished)
	n = x.ID
	e.send(id, "stop")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v, want done", got)
	}
	if pending := e.open(id).Pending; len(pending) != 0 {
		t.Fatalf("pending cards for finished run: %+v", pending)
	}
	if !strings.Contains(e.transcript(id), fmt.Sprintf("run %d is not active or proposed", n)) {
		t.Fatalf("tool result is not the finished-run error:\n%s", e.transcript(id))
	}
	if got := stopSwarmRun(t, e, id, n); got.State != history.RunFinished {
		t.Fatalf("run after stop_swarm: %+v, want finished", got)
	}
}

// Сценарий «Идущий прогон»: карточка и результат остановки не меняются.
func TestStopSwarmRunningRunUnchanged(t *testing.T) {
	t.Parallel()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, _ := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	x := swmPropose(e, id, "running run")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, x.ID))
	swmWaitRun(e, id, x.ID, history.RunRunning)
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	stopSwarmCard(t, p, n,
		fmt.Sprintf("Stop swarm run %d?", n), fmt.Sprintf("Stop run %d", n), "Keep it running")
	e.must(e.svc.Answer(context.Background(), id, p.ID, []chat.Answer{{Selected: []int{0}}}))
	e.ended(id, 1)
	if !strings.Contains(e.transcript(id), `"content":"stopped"`) {
		t.Fatalf("tool result is not stopped:\n%s", e.transcript(id))
	}
	if got := swmWaitRun(e, id, n, history.RunInterrupted); got.State != history.RunInterrupted {
		t.Fatalf("run after stop: %+v, want interrupted", got)
	}
}

// Сценарий «Предложенный прогон уже в очереди»: пока карточка ждала ответа,
// прогон подтвердили, поэтому отказ по карточке называет новое состояние,
// а прогон не меняется.
func TestStopSwarmDeclineAfterQueued(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e, g := swmNew(t, st, true)
	swmGit(e)
	id := e.create()
	release := make(chan struct{})
	g.set(swmGate(release, swmReady))
	blocker := swmPropose(e, id, "blocker run")
	e.must(e.svc.ConfirmSwarm(ctx, id, blocker.ID))
	swmWaitRun(e, id, blocker.ID, history.RunRunning)
	x := swmPropose(e, id, "proposed run")
	n = x.ID
	e.send(id, "stop")
	p := waitStopSwarmCard(t, e, id)
	stopSwarmCard(t, p, n,
		fmt.Sprintf("Decline proposed swarm run %d?", n), fmt.Sprintf("Decline run %d", n), "Keep it")
	e.must(e.svc.ConfirmSwarm(ctx, id, n))
	swmWaitRun(e, id, n, history.RunQueued)
	e.must(e.svc.Answer(ctx, id, p.ID, []chat.Answer{{Selected: []int{0}}}))
	e.ended(id, 1)
	if got := stopSwarmRun(t, e, id, n); got.State != history.RunQueued {
		t.Fatalf("run after late decline: %+v, want queued", got)
	}
	transcript := e.transcript(id)
	if !strings.Contains(transcript, fmt.Sprintf("swarm run %d is queued, not waiting for confirmation", n)) ||
		strings.Contains(transcript, `"content":"declined"`) {
		t.Fatalf("tool result is not the queued-state error:\n%s", transcript)
	}
}

// Сценарий «Описание инструмента»: stop_swarm обещает и остановку активного
// прогона, и отказ от предложенного.
func TestStopSwarmDescription(t *testing.T) {
	t.Parallel()
	st := chtNewStand(t, chtSteps(chtText("ok")))
	e := chtNew(t, st, nil)
	id := e.create()
	e.send(id, "check tools")
	e.ended(id, 1)
	requests := st.all()
	if len(requests) == 0 {
		t.Fatal("no request recorded")
	}
	for _, tool := range requests[0].Tools {
		if tool.Name == "stop_swarm" {
			if want := "Ask the user to stop an active swarm run in this session or decline a proposed one."; tool.Description != want {
				t.Fatalf("stop_swarm description: %q, want %q", tool.Description, want)
			}
			return
		}
	}
	t.Fatal("stop_swarm tool is not declared")
}

// Сценарий «Чужой прогон»: stop_swarm из другого диалога сохраняет прежнее
// поведение загрузки прогона и не показывает карточку.
func TestStopSwarmOtherSessionUnchanged(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var n int64
	st := chtNewStand(t, func(i int, r chtRequest) chtReply {
		if i == 0 {
			return chtCalls(chtCall("q", "stop_swarm", fmt.Sprintf(`{"run_id":%d}`, n)))
		}
		return chtText("ok")
	})
	e := chtNew(t, st, nil)
	id := e.create()
	other, err := e.store.CreateSession(ctx, history.Session{Repo: t.TempDir(), Title: "other session"})
	e.must(err)
	v, err := e.store.AddRun(ctx, history.Run{SessionID: other.ID, Task: "other run", Slider: "cheap"})
	e.must(err)
	n = v.ID
	e.send(id, "stop")
	if got := e.ended(id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v, want done", got)
	}
	if pending := e.open(id).Pending; len(pending) != 0 {
		t.Fatalf("pending cards for other session run: %+v", pending)
	}
	if !strings.Contains(e.transcript(id), "not found") {
		t.Fatalf("tool result is not the other-session error:\n%s", e.transcript(id))
	}
}
