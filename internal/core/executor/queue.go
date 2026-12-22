package executor

import (
	"context"
	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/timing"
	"slices"
	"sync"
)

// Queue — очередь команд проекта на одно место (serial-commands, design §1):
// набор с serial: true исполняет в рое не больше одной такой команды. Порядок —
// по обращению. Нулевое значение готово к работе; nil — очереди нет.
type Queue struct {
	mu      sync.Mutex
	busy    bool
	waiters []chan struct{} // закрытый канал — место отдано этому ожидающему
}

// Acquire занимает очередь; onWait (nil — не нужен) зовётся до ожидания и только
// если место занято. Место держится до release, повторный вызов которого ничего не
// делает. При отмене ctx — его ошибка, очередь не занята.
func (q *Queue) Acquire(ctx context.Context, onWait func()) (release func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if q == nil {
		return func() {}, nil
	}
	q.mu.Lock()
	if !q.busy {
		q.busy = true
		q.mu.Unlock()
		return sync.OnceFunc(q.next), nil
	}
	turn := make(chan struct{})
	q.waiters = append(q.waiters, turn)
	q.mu.Unlock()
	if onWait != nil {
		onWait()
	}
	select {
	case <-turn:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		q.leave(turn)
		return nil, err
	}
	return sync.OnceFunc(q.next), nil
}

// next отдаёт место первому ожидающему; ожидающих нет — место свободно.
func (q *Queue) next() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.waiters) == 0 {
		q.busy = false
		return
	}
	close(q.waiters[0])
	q.waiters = q.waiters[1:]
}

// leave убирает отменённого ожидающего; уже полученное место переходит дальше.
func (q *Queue) leave(turn chan struct{}) {
	q.mu.Lock()
	i := slices.Index(q.waiters, turn)
	if i >= 0 {
		q.waiters = slices.Delete(q.waiters, i, i+1)
	}
	q.mu.Unlock()
	if i < 0 {
		q.next()
	}
}

type projectQueueKey struct{}

// WithProjectQueue связывает параллельные прогоны одного проекта.
func WithProjectQueue(ctx context.Context, q *Queue) context.Context {
	return context.WithValue(ctx, projectQueueKey{}, q)
}
func ProjectQueue(ctx context.Context) *Queue {
	q, _ := ctx.Value(projectQueueKey{}).(*Queue)
	return q
}

// ProjectCommand ставит отдельную проверку или подготовку в общую очередь.
func ProjectCommand[T any](ctx context.Context, serial bool, run func() (T, error)) (T, error) {
	if q := ProjectQueue(ctx); serial && q != nil {
		var finish func(string)
		release, err := q.Acquire(ctx, func() { _, finish = timing.Begin(ctx, "waiting_command") })
		if finish != nil {
			finish(timing.Result(ctx, err))
		}
		if err != nil {
			var zero T
			return zero, err
		}
		defer release()
	}
	return run()
}

// RunTestWriter разделяет очередь команд с кандидатами. Внешний CLI
// выполняет команды сам, поэтому занимает место до завершения процесса.
func RunTestWriter(ctx context.Context, exec Executor, start func(), req ExecRequest) (ExecResult, error) {
	serial := req.Toolchain != nil && req.Toolchain.Serial
	cli := req.Profile.ExecutorName() == config.ExecutorCLI && req.Profile.Kind != config.KindCodexSub
	if serial && !cli {
		req.Queue = ProjectQueue(ctx)
	}
	return ProjectCommand(ctx, serial && cli, func() (ExecResult, error) {
		if err := ctx.Err(); err != nil {
			return ExecResult{}, err
		}
		if start != nil {
			start()
		}
		execCtx, finish := timing.Begin(ctx, "executor")
		res, err := exec.Run(execCtx, req)
		finish(timing.Completed(ctx, err, res.TimedOut, res.IsError || res.ExitCode != 0))
		return res, err
	})
}
