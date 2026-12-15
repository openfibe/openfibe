package native

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/toolchain"
)

// serial-commands 1.3: ожидание очереди не входит в срок агента и видно в ходе.

func queueRequest(t *testing.T, limit time.Duration, replies ...fakeReply) (executor.ExecRequest, *executor.Queue) {
	t.Helper()
	_, srv := newFakeModel(t, replies...)
	req := testRequest(t, srv)
	req.Toolchain = &toolchain.Toolchain{Name: "custom", Serial: true, Commands: []string{"echo", "sleep"}}
	req.Timeout, req.Queue = limit, &executor.Queue{}
	return req, req.Queue
}

func queueCommand(cmd string) fakeReply {
	return fakeOK(fakeMessage("tool_use", "", fakeToolUse("t1", "terminal", `{"command":"`+cmd+`"}`)))
}

// Сценарий «Долгая очередь»: занята дольше срока агента.
func TestQueueWaitOutsideAgentLimit(t *testing.T) {
	req, q := queueRequest(t, time.Second, queueCommand("echo hi"), fakeOK(fakeMessage("end_turn", "", fakeText("ок"))))
	release, _ := q.Acquire(context.Background(), nil)
	var got []executor.AgentProgress
	req.OnProgress = func(p executor.AgentProgress) {
		got = append(got, p)
		if p.Waiting {
			time.AfterFunc(1500*time.Millisecond, release)
		}
	}
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil || res.TimedOut || res.IsError || !strings.Contains(string(res.RawOutput), `exit=0\nhi`) {
		t.Fatalf("Run: %v, %v\n%s", res.TimedOut, err, res.RawOutput)
	}
	var steps []string
	for _, p := range got {
		if p.Tool != "" {
			s := p.Tool + " " + p.Target
			if p.Waiting {
				s = "waiting " + s
			}
			steps = append(steps, s)
		}
	}
	if want := []string{"terminal echo hi", "waiting terminal echo hi", "terminal echo hi"}; !slices.Equal(steps, want) {
		t.Errorf("ход %q", steps)
	}
	if next, err := q.Acquire(context.Background(), func() { t.Error("очередь не освобождена") }); err == nil {
		next()
	}
}

// Срок, истёкший на команде после ожидания, — TimedOut, как у обычного срока.
func TestQueueAgentLimitAfterWait(t *testing.T) {
	req, q := queueRequest(t, 600*time.Millisecond, queueCommand("sleep 30"))
	release, _ := q.Acquire(context.Background(), nil)
	req.OnProgress = func(p executor.AgentProgress) {
		if p.Waiting {
			time.AfterFunc(700*time.Millisecond, release)
		}
	}
	start := time.Now()
	res, err := testExecutor().Run(context.Background(), req)
	if err != nil || !res.TimedOut || !strings.Contains(string(res.RawOutput), "timed out") {
		t.Fatalf("Run: %v, %v\n%s", res.TimedOut, err, res.RawOutput)
	}
	if d := time.Since(start); d < 1200*time.Millisecond || d > 15*time.Second {
		t.Errorf("завершился через %s", d)
	}
}

// Сценарий «Отмена в очереди».
func TestQueueCancelWhileWaiting(t *testing.T) {
	req, q := queueRequest(t, time.Minute, queueCommand("echo hi"))
	release, _ := q.Acquire(context.Background(), nil)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req.OnProgress = func(p executor.AgentProgress) {
		if p.Waiting {
			cancel()
		}
	}
	if _, err := testExecutor().Run(ctx, req); !errors.Is(err, context.Canceled) {
		t.Fatalf("Run: %v", err)
	}
}

func TestWorkLimit(t *testing.T) {
	l := newWorkLimit(context.Background(), 60*time.Millisecond)
	defer l.stop()
	child, cancel := context.WithTimeout(l, time.Minute)
	defer cancel()
	l.pause()
	time.Sleep(150 * time.Millisecond)
	if l.Err() != nil {
		t.Fatalf("срок шёл на паузе: %v", l.Err())
	}
	l.resume()
	select {
	case <-child.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("срок не истёк")
	}
	if !errors.Is(l.Err(), context.DeadlineExceeded) || !errors.Is(child.Err(), context.DeadlineExceeded) {
		t.Errorf("ошибки: %v, %v", l.Err(), child.Err())
	}
	parent, stop := context.WithCancel(context.Background())
	m := newWorkLimit(parent, time.Minute)
	defer m.stop()
	stop()
	<-m.Done()
	if !errors.Is(m.Err(), context.Canceled) {
		t.Errorf("отмена вызывающего: %v", m.Err())
	}
	var none *workLimit // без срока
	none.pause()
	none.resume()
}
