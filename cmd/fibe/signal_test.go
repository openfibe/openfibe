package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/run"
)

func sendSelf(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		t.Fatalf("отправка сигнала %v самому себе: %v", sig, err)
	}
}

// Первый сигнал отменяет контекст и один раз вызывает onSignal; повторные поглощаются
// и не убивают процесс до вызова stop.
func TestSignalContextCancelsOnceAndAbsorbsRepeats(t *testing.T) {
	var calls int32
	var got atomic.Value
	ctx, stop := signalContext(context.Background(), func(s os.Signal) {
		atomic.AddInt32(&calls, 1)
		got.Store(s)
	})
	defer stop()

	if ctx.Err() != nil {
		t.Fatalf("до сигнала контекст не должен быть отменён: %v", ctx.Err())
	}

	sendSelf(t, syscall.SIGTERM)
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("контекст не отменён после SIGTERM")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("ожидали context.Canceled, получили %v", ctx.Err())
	}
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("onSignal должен быть вызван ровно один раз до отмены, вызовов: %d", n)
	}
	if s, _ := got.Load().(os.Signal); s != syscall.SIGTERM {
		t.Fatalf("onSignal должен получить SIGTERM, получил %v", got.Load())
	}

	// Повторные сигналы во время остановки: процесс жив, onSignal больше не вызывается.
	sendSelf(t, syscall.SIGTERM)
	sendSelf(t, syscall.SIGINT)
	time.Sleep(300 * time.Millisecond)
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("повторные сигналы не должны вызывать onSignal, вызовов: %d", n)
	}
}

func TestSignalContextNilCallbackAndSIGINT(t *testing.T) {
	ctx, stop := signalContext(context.Background(), nil)
	defer stop()

	sendSelf(t, syscall.SIGINT)
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("контекст не отменён после SIGINT")
	}
}

func TestSignalContextFollowsParentAndStop(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	var calls int32
	ctx, stop := signalContext(parent, func(os.Signal) { atomic.AddInt32(&calls, 1) })
	cancelParent()
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("отмена родительского контекста должна отменять дочерний")
	}
	stop()

	ctx2, stop2 := signalContext(context.Background(), func(os.Signal) { atomic.AddInt32(&calls, 1) })
	stop2()
	select {
	case <-ctx2.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("stop должен отменять контекст")
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("onSignal вызывается только по сигналу, вызовов: %d", n)
	}
}

func TestInterruptSignals(t *testing.T) {
	has := func(list []os.Signal, sig os.Signal) bool {
		for _, s := range list {
			if s == sig {
				return true
			}
		}
		return false
	}

	ignored := interruptSignals(true)
	if len(ignored) != 2 || !has(ignored, syscall.SIGINT) || !has(ignored, syscall.SIGTERM) {
		t.Fatalf("при заглушённом SIGHUP перехватываются только SIGINT и SIGTERM, получили %v", ignored)
	}
	if has(ignored, syscall.SIGHUP) {
		t.Fatalf("заглушённый SIGHUP не должен перехватываться")
	}

	normal := interruptSignals(false)
	if len(normal) != 3 || !has(normal, syscall.SIGINT) || !has(normal, syscall.SIGTERM) || !has(normal, syscall.SIGHUP) {
		t.Fatalf("без заглушения перехватываются SIGINT, SIGTERM и SIGHUP, получили %v", normal)
	}
}

func TestRunExitCode(t *testing.T) {
	rep := func(st run.Status) *run.RunReport { return &run.RunReport{TaskID: "x", Status: st} }
	canceled := fmt.Errorf("прогон прерван: %w", context.Canceled)
	plain := errors.New("сбой")

	cases := []struct {
		name        string
		rep         *run.RunReport
		err         error
		interrupted bool
		want        int
	}{
		{"прерывание до отчёта", nil, canceled, true, 130},
		{"прерывание со статусом INTERRUPTED", rep(run.StatusInterrupted), canceled, true, 130},
		{"прерванный select остался JUDGE_UNAVAILABLE", rep(run.StatusJudgeUnavailable), canceled, true, 130},
		{"прерывание после ответа судьи (NEEDS_HUMAN)", rep(run.StatusNeedsHuman), plain, true, 130},
		{"прерывание без ошибки", rep(run.StatusReadyForReview), nil, true, 130},
		{"успех", rep(run.StatusReadyForReview), nil, false, 0},
		{"успех без судьи", rep(run.StatusReadyForReviewUnjudged), nil, false, 0},
		{"нужен человек", rep(run.StatusNeedsHuman), nil, false, 1},
		{"судья недоступен", rep(run.StatusJudgeUnavailable), nil, false, 3},
		{"ошибка выполнения без отчёта", nil, plain, false, 1},
		{"ошибка выполнения с отчётом", rep(run.StatusNeedsHuman), plain, false, 1},
	}
	for _, c := range cases {
		if got := runExitCode(c.rep, c.err, c.interrupted); got != c.want {
			t.Errorf("%s: runExitCode = %d, ожидали %d", c.name, got, c.want)
		}
	}

	if got := exitCodeFor(run.StatusInterrupted); got != 130 {
		t.Fatalf("exitCodeFor(INTERRUPTED) = %d, ожидали 130", got)
	}
}
