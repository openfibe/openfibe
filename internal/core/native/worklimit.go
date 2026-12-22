package native

import (
	"context"
	"sync"
	"time"
)

// workLimit — контекст со сроком работы, который можно приостановить
// (serial-commands, design §3): context.WithTimeout продлить нельзя. По истечении
// Err — context.DeadlineExceeded, как у обычного срока. Deadline — вызывающего: свой
// из-за остановок сдвигается. Канал свой, а не вложенного контекста: иначе
// производные контексты получили бы Canceled вместо DeadlineExceeded.
type workLimit struct {
	context.Context // контекст вызывающего: значения и его отмена
	done            chan struct{}
	unhook          func() bool

	mu      sync.Mutex
	err     error
	timer   *time.Timer
	started time.Time     // с какого момента идёт остаток; нулевое — приостановлен
	left    time.Duration // остаток на started
}

func newWorkLimit(parent context.Context, d time.Duration) *workLimit {
	l := &workLimit{Context: parent, done: make(chan struct{}), started: time.Now(), left: d}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.timer = time.AfterFunc(d, l.expire)
	l.unhook = context.AfterFunc(parent, func() { l.finish(parent.Err()) })
	return l
}

func (l *workLimit) Done() <-chan struct{} { return l.done }

func (l *workLimit) Err() error {
	// Отмена родителя может опередить обработчик AfterFunc.
	if err := l.Context.Err(); err != nil {
		l.finish(err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// expire — сработал таймер; остановка или продление могли его опередить.
func (l *workLimit) expire() {
	l.mu.Lock()
	due := !l.started.IsZero() && time.Since(l.started) >= l.left
	if due {
		l.finishLocked(context.DeadlineExceeded)
	}
	l.mu.Unlock()
}

func (l *workLimit) finish(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.finishLocked(err)
}
func (l *workLimit) finishLocked(err error) {
	if l.err == nil {
		l.err = err
		close(l.done)
	}
}

// pause останавливает отсчёт до resume; nil — срока нет.
func (l *workLimit) pause() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.started.IsZero() {
		return
	}
	l.timer.Stop()
	l.left -= time.Since(l.started)
	if l.left <= 0 {
		l.finishLocked(context.DeadlineExceeded)
	}
	l.started = time.Time{}
}

func (l *workLimit) resume() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.started.IsZero() {
		return
	}
	l.started = time.Now()
	l.timer.Reset(max(l.left, 0))
}

// stop освобождает таймер и производные контексты.
func (l *workLimit) stop() {
	l.unhook()
	l.timer.Stop()
	l.finish(context.Canceled)
}
