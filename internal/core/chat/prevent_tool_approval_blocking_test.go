package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/codex/codextest"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// preventApprovalExplore — субагент explore для тестов prevent-tool-approval-blocking:
// отвечает сразу, чтобы независимый поиск можно было увидеть до решения по команде.
type preventApprovalExplore struct {
	mu               sync.Mutex
	calls            int
	started, release chan struct{}
}

func (e *preventApprovalExplore) Run(_ context.Context, _ executor.ExecRequest) (executor.ExecResult, error) {
	e.mu.Lock()
	e.calls++
	e.mu.Unlock()
	if e.started != nil {
		close(e.started)
		<-e.release
	}
	return executor.ExecResult{
		ResultText:  "found alpha in a.txt",
		RawOutput:   []byte(`[]`),
		FullOutput:  []byte(`[]`),
		InputTokens: 1, OutputTokens: 1,
	}, nil
}

func preventApprovalExploreOptions() func(*chat.Options) {
	return func(o *chat.Options) { o.Explorer = &preventApprovalExplore{} }
}

func preventWaitAnswer(t *testing.T, c *cxEnv, id string, timeout time.Duration) (codextest.Answer, bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if a, ok := codextest.Answers(c.log)[id]; ok {
			return a, true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return codextest.Answer{}, false
}

func preventFileExists(c interface{ path(string) string }, name string) bool {
	_, err := os.Stat(c.path(name))
	return err == nil
}

func preventCountLogCalls(t *testing.T, c *clEnv, id string) int {
	t.Helper()
	n := 0
	for _, l := range fakeReadLog(filepath.Join(c.dir, "log.jsonl")) {
		if l.Call == id {
			n++
		}
	}
	return n
}

// Codex: terminal ждёт решения, а независимые read_file и explore завершаются
// до решения; изменяющая запись ждёт очереди и порядок результатов сохранён.
func TestPreventToolApprovalBlockingCodexReadsCompleteWhileTerminalWaits(t *testing.T) {
	t.Parallel()
	term := cxCall("exec-term", "terminal", `{"command":"touch marker"}`)
	read := cxCall("exec-read", "read_file", `{"path":"a.txt"}`)
	signal := filepath.Join(t.TempDir(), "ready")
	read.WaitFile = signal
	explore := cxCall("exec-explore", "explore", `{"tasks":[{"title":"find","prompt":"find alpha"}]}`)
	explore.WaitFile = signal
	write := cxCall("exec-write", "write_file", `{"path":"queued.txt","content":"queued"}`)
	write.WaitFile = signal
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{term, read, explore, write}, Parallel: true}, codextest.Reply{Text: "Done."}),
	}}, fakeScript{}, preventApprovalExploreOptions())
	c.write("a.txt", "alpha")
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAsk))
	c.send(c.id, "work")
	card := c.card(c.id, 1)
	var payload chat.CommandCard
	c.must(json.Unmarshal(card.Payload, &payload))
	if payload.ToolUseID != "exec-term" || payload.Command != "touch marker" {
		t.Fatalf("card payload: %+v", payload)
	}

	c.must(os.WriteFile(signal, nil, 0600))
	readAns, ok := preventWaitAnswer(t, c, "exec-read", 5*time.Second)
	if !ok {
		_ = c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true})
		c.ended(c.id, 1)
		t.Fatalf("read_file did not complete while terminal waited: answers %+v", codextest.Answers(c.log))
	}
	if readAns.IsError || !strings.Contains(readAns.Text, "alpha") {
		t.Errorf("read answer: %+v", readAns)
	}
	exploreAns, ok := preventWaitAnswer(t, c, "exec-explore", 5*time.Second)
	if !ok {
		_ = c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true})
		c.ended(c.id, 1)
		t.Fatalf("explore did not complete while terminal waited: answers %+v", codextest.Answers(c.log))
	}
	if exploreAns.IsError || !strings.Contains(exploreAns.Text, "found alpha") {
		t.Errorf("explore answer: %+v", exploreAns)
	}

	if _, ok := codextest.Answers(c.log)["exec-write"]; ok {
		t.Errorf("write completed before terminal decision: answers %+v", codextest.Answers(c.log))
	}
	if preventFileExists(c, "queued.txt") {
		t.Errorf("queued write ran before terminal decision")
	}
	if _, ok := codextest.Answers(c.log)["exec-term"]; ok {
		t.Errorf("terminal completed before decision: answers %+v", codextest.Answers(c.log))
	}

	c.must(c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	for _, id := range []string{"exec-term", "exec-read", "exec-explore", "exec-write"} {
		if a, ok := codextest.Answers(c.log)[id]; !ok || a.IsError {
			t.Errorf("answer for %+v: %+v", id, a)
		}
	}
	if !preventFileExists(c, "marker") || !preventFileExists(c, "queued.txt") {
		t.Errorf("files after decision: marker %+v queued %+v", preventFileExists(c, "marker"), preventFileExists(c, "queued.txt"))
	}
	want := map[string]int{"exec-term": 1, "exec-read": 1, "exec-explore": 1, "exec-write": 1}
	if got := c.results(1); !reflect.DeepEqual(got, want) {
		t.Fatalf("history results: got %+v want %+v", got, want)
	}
	tr := c.transcript(c.id)
	readAt, termAt, writeAt := strings.Index(tr, `"tool_use_id":"exec-read"`), strings.Index(tr, `"tool_use_id":"exec-term"`), strings.Index(tr, `"tool_use_id":"exec-write"`)
	if readAt < 0 || termAt < 0 || writeAt < 0 || readAt > termAt || termAt > writeAt {
		t.Errorf("history order read/term/write: %+v", []int{readAt, termAt, writeAt})
	}
}

// Codex: HTTP-вызов terminal отменяется до решения — карточка закрывается,
// обработчик решения удаляется, запоздалое согласие команду не запускает,
// а ход не отменяется.
func TestPreventToolApprovalBlockingCodexCancelWaitingHTTPAndLateConsent(t *testing.T) {
	for _, name := range []string{"terminal", "run_stage"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			args := `{"command":"touch marker"}`
			if name == "run_stage" {
				args = `{"id":"full"}`
			}
			term := cxCall("exec-cancel", name, args)
			term.CancelFile = filepath.Join(t.TempDir(), "cancel")
			search := cxCall("busy", "explore", `{"tasks":[{"title":"find","prompt":"find alpha"}]}`)
			search.WaitFile = filepath.Join(t.TempDir(), "ready")
			scout := &preventApprovalExplore{started: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(scout.release) })
			defer release()
			c := cxNew(t, codextest.App{Turns: []codextest.Turn{
				cxTurn(codextest.Reply{Parallel: true, Calls: []codextest.AppCall{term, search}}, codextest.Reply{Text: "Still here.", Hang: true}),
			}}, fakeScript{}, func(o *chat.Options) { o.Explorer = scout })
			if name == "run_stage" {
				stageTask(c.chtEnv, c.id, config.Stage{ID: "full", Command: []string{"touch", "marker"}})
			}
			c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAsk))
			c.send(c.id, "work")
			card := c.card(c.id, 1)
			c.must(os.WriteFile(search.WaitFile, nil, 0600))
			select {
			case <-scout.started:
			case <-time.After(5 * time.Second):
				t.Fatal("explore blocked")
			}
			c.must(os.WriteFile(term.CancelFile, nil, 0600))
			if _, ok := preventWaitAnswer(t, c, "exec-cancel", 5*time.Second); !ok {
				t.Fatalf("codex did not give up on the waiting HTTP call: answers %+v", codextest.Answers(c.log))
			}
			var state chat.State
			deadline := time.Now().Add(3 * time.Second)
			for {
				state = c.open(c.id)
				if len(state.Pending) == 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("pending card after HTTP cancellation: %+v", state.Pending)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if len(state.Turns) == 0 || state.Turns[0].State != history.TurnRunning {
				t.Fatalf("turn after HTTP cancellation: %+v", state.Turns)
			}
			if err := c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true}); err == nil {
				t.Fatalf("late decision accepted after cancellation")
			}

			release()
			if ans, ok := preventWaitAnswer(t, c, "busy", 5*time.Second); !ok || ans.IsError {
				t.Fatal("explore failed", ans)
			}
			if preventFileExists(c, "marker") {
				t.Fatalf("late consent launched the command")
			}
			c.must(c.svc.Stop(context.Background(), c.id))
			if got := c.ended(c.id, 1); got.State != history.TurnStopped {
				t.Fatalf("turn after stop: %+v", got)
			}
			if got := c.results(1); got["exec-cancel"] != 1 {
				t.Fatalf("history results after cancellation: %+v", got)
			}
		})
	}
}

// Codex: уже начатая после согласия команда не отменяется разрывом HTTP.
func TestPreventToolApprovalBlockingCodexStartedChangeSurvivesHTTPBreak(t *testing.T) {
	t.Parallel()
	term := cxCall("exec-started", "terminal", `{"command":"touch began.txt; while [ ! -e proceed ]; do sleep 0.02; done; touch done.txt"}`)
	term.CancelFile = filepath.Join(t.TempDir(), "cancel")
	c := cxNew(t, codextest.App{Turns: []codextest.Turn{
		cxTurn(codextest.Reply{Calls: []codextest.AppCall{term}}, codextest.Reply{Text: "Still here.", Hang: true}),
	}}, fakeScript{}, nil)
	c.must(c.svc.SetPermissions(context.Background(), c.id, chat.PermAsk))
	c.send(c.id, "work")
	card := c.card(c.id, 1)
	c.must(c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true}))
	deadline := time.Now().Add(5 * time.Second)
	for !preventFileExists(c, "began.txt") {
		if time.Now().After(deadline) {
			t.Fatalf("approved command did not start: answers %+v", codextest.Answers(c.log))
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.must(os.WriteFile(term.CancelFile, nil, 0600))
	if ans, ok := preventWaitAnswer(t, c, "exec-started", 5*time.Second); !ok || !ans.IsError {
		t.Fatalf("expected disconnected client: %+v", ans)
	}
	c.write("proceed", "")
	if state := c.open(c.id); len(state.Turns) == 0 || state.Turns[0].State != history.TurnRunning {
		t.Fatalf("turn after HTTP break: %+v", state.Turns)
	}
	deadline = time.Now().Add(5 * time.Second)
	for !preventFileExists(c, "done.txt") {
		if time.Now().After(deadline) {
			t.Fatalf("started change was cancelled by HTTP break")
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.must(c.svc.Stop(context.Background(), c.id))
	if got := c.ended(c.id, 1); got.State != history.TurnStopped {
		t.Fatalf("turn after stop: %+v", got)
	}
	if got := c.results(1); got["exec-started"] != 1 {
		t.Fatalf("history results for started change: %+v", got)
	}
}

// Claude: отказ по terminal привязан к его ToolUseID, последующие чтение,
// explore и запись — ровно по одному результату на вызов, в порядке шагов.
func TestPreventToolApprovalBlockingClaudeDenyThenReadsAndWriteOnce(t *testing.T) {
	t.Parallel()
	signal := filepath.Join(t.TempDir(), "ready")
	batch := step("", call("pt-term", "terminal", `{"command":"touch b.txt"}`), call("pt-read", "read_file", `{"path":"a.txt"}`), call("pt-explore", "explore", `{"tasks":[{"title":"find","prompt":"find alpha"}]}`))
	batch.ParallelAfter = signal
	c := clNew(t, fakeScript{Runs: [][]fakeStep{{batch, step("", call("pt-write", "write_file", `{"path":"c.txt","content":"cee"}`)), step("Done.")}}}, preventApprovalExploreOptions())
	c.write("a.txt", "alpha")
	c.send(c.id, "work")
	card := c.card(c.id, 1)
	var payload chat.CommandCard
	c.must(json.Unmarshal(card.Payload, &payload))
	if payload.ToolUseID != "pt-term" || payload.Command != "touch b.txt" {
		t.Fatalf("card payload: %+v", payload)
	}
	c.must(os.WriteFile(signal, nil, 0600))
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := c.result("pt-explore"); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Claude reads blocked")
		}
		time.Sleep(10 * time.Millisecond)
	}
	c.must(c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: false, Comment: "no"}))
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	if preventFileExists(c, "b.txt") {
		t.Fatalf("denied command ran")
	}
	if got := c.read("c.txt"); got != "cee" {
		t.Fatalf("write result: %+v", got)
	}
	for _, id := range []string{"pt-term", "pt-read", "pt-explore", "pt-write"} {
		if n := preventCountLogCalls(t, c, id); n != 1 {
			t.Errorf("log calls for %+v: %+v", id, n)
		}
		if _, ok := c.result(id); !ok {
			t.Errorf("no result for %+v", id)
		}
	}
	if r, _ := c.result("pt-read"); r.IsError || !strings.Contains(r.Result, "alpha") {
		t.Errorf("read result: %+v", r)
	}
	if r, _ := c.result("pt-explore"); r.IsError || !strings.Contains(r.Result, "found alpha") {
		t.Errorf("explore result: %+v", r)
	}
	if r, _ := c.result("pt-term"); !r.IsError {
		t.Errorf("denied terminal should be an error result: %+v", r)
	}
	tr := c.transcript(c.id)
	for _, id := range []string{"pt-term", "pt-read", "pt-explore", "pt-write"} {
		if n := strings.Count(tr, `"tool_use_id":"`+id+`"`); n != 1 {
			t.Errorf("history tool_use_id %+v count: %+v", id, n)
		}
	}
}

// Claude: повторное решение по уже закрытой карточке не запускает команду
// второй раз и не создаёт второй результат.
func TestPreventToolApprovalBlockingClaudeDuplicateDecisionDoesNotRerun(t *testing.T) {
	t.Parallel()
	c := clNew(t, fakeScript{Runs: [][]fakeStep{
		{step("", call("pt-once", "terminal", `{"command":"touch once.txt"}`)), step("Done.")},
	}}, nil)
	c.send(c.id, "work")
	card := c.card(c.id, 1)
	c.must(c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true}))
	if err := c.svc.Decide(context.Background(), c.id, card.ID, chat.Decision{Allow: true}); err == nil {
		t.Fatalf("duplicate decision accepted")
	}
	if got := c.ended(c.id, 1); got.State != history.TurnDone {
		t.Fatalf("turn: %+v", got)
	}
	if !preventFileExists(c, "once.txt") {
		t.Fatalf("approved command did not run")
	}
	if n := preventCountLogCalls(t, c, "pt-once"); n != 1 {
		t.Fatalf("log calls for pt-once: %+v", n)
	}
}
