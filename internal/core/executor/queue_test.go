package executor

import (
	"context"
	"errors"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/toolchain"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// serial-commands 1.1, спека project-toolchain «Команды проекта по одной».

// queueWait занимает очередь в горутине и возвращается, когда та встала в ожидание.
func queueWait(t *testing.T, q *Queue, ctx context.Context, done func(release func(), err error)) {
	t.Helper()
	waiting := make(chan struct{})
	go func() {
		done(q.Acquire(ctx, func() { close(waiting) }))
	}()
	select {
	case <-waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("ожидание не началось")
	}
}

func TestQueueIsFIFO(t *testing.T) {
	q := &Queue{}
	release, err := q.Acquire(context.Background(), func() { t.Error("свободная очередь не ждёт") })
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan int, 5)
	var busy atomic.Int32
	for i := range 5 {
		queueWait(t, q, context.Background(), func(release func(), err error) {
			if err != nil || busy.Add(1) != 1 {
				t.Errorf("%d: занято не одним: %v", i, err)
			}
			time.Sleep(time.Millisecond)
			busy.Add(-1)
			got <- i
			release()
		})
	}
	release()
	var order []int
	for range 5 {
		order = append(order, <-got)
	}
	if !slices.Equal(order, []int{0, 1, 2, 3, 4}) {
		t.Fatalf("порядок %v", order)
	}
}

// Сценарий «Отмена в очереди»: отменённый уходит сразу и места не теряет.
func TestQueueCancel(t *testing.T) {
	q := &Queue{}
	release, _ := q.Acquire(context.Background(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	queueWait(t, q, ctx, func(_ func(), err error) { errs <- err })
	next := make(chan func(), 1)
	queueWait(t, q, context.Background(), func(release func(), _ error) { next <- release })
	cancel()
	if err := <-errs; !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка %v", err)
	}
	release()
	(<-next)()
	// Отменённый до обращения не занимает и свободную очередь.
	if _, err := q.Acquire(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка %v", err)
	}
	last, err := q.Acquire(context.Background(), func() { t.Error("очередь осталась занятой") })
	if err != nil {
		t.Fatal(err)
	}
	last()
}

// Место отдано ожидающему в тот же момент, когда его отменили: оно идёт дальше, а не теряется.
func TestQueueCancelledWithTurn(t *testing.T) {
	q := &Queue{}
	release, _ := q.Acquire(context.Background(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := q.Acquire(ctx, func() { release(); cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка %v", err)
	}
	next, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if _, err := q.Acquire(next, nil); err != nil {
		t.Fatalf("место потеряно: %v", err)
	}
}

// Повторное освобождение не отпускает чужое место.
func TestQueueReleaseTwice(t *testing.T) {
	q := &Queue{}
	first, _ := q.Acquire(context.Background(), nil)
	first()
	second, _ := q.Acquire(context.Background(), nil)
	first()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := q.Acquire(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("чужое место отпущено: %v", err)
	}
	second()
}

func TestQueueNil(t *testing.T) {
	var q *Queue
	for range 2 { // очереди нет: никто никого не ждёт
		if release, err := q.Acquire(context.Background(), nil); err != nil || release == nil {
			t.Fatalf("release %v, err %v", release != nil, err)
		}
	}
}

func TestProjectCommandWaitsForCandidate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &Queue{}
		ctx := WithProjectQueue(t.Context(), q)
		release, err := q.Acquire(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		started := make(chan struct{})
		go func() {
			_, err := ProjectCommand(ctx, true, func() (int, error) { close(started); return 0, nil })
			if err != nil {
				t.Error(err)
			}
		}()
		synctest.Wait()
		select {
		case <-started:
			t.Fatal("base gate overlapped candidate")
		default:
		}
		release()
		<-started
	})
}

func TestCancelledWriterNotCharged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := &Queue{}
		ctx, cancel := context.WithCancel(WithProjectQueue(t.Context(), q))
		defer cancel()
		release, err := q.Acquire(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		done := make(chan error)
		go func() {
			_, err := RunTestWriter(ctx, nil, func() { t.Error("charged before admission") }, ExecRequest{Profile: config.Profile{Executor: config.ExecutorCLI}, Toolchain: &toolchain.Toolchain{Serial: true}})
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}
