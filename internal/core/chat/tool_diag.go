package chat

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// Диагностика отмен инструментов (diagnose-tool-context-cancellation): ход
// связывает события по локальному ID хода и вызова. Включается только при
// OPENFIBE_TOOL_DIAGNOSTICS=1; приёмник приходит из composition root через
// chat.Options.ToolDiag. Хронология фиксирует наблюдения (ожидание блокировок,
// чтение правил, итог снимка, запуск действия, отмены и закрытие сервера) без
// вывода о причинности: при гонке видны оба наблюдения, при нехватке данных
// причина остаётся неизвестной.

// diagSink — приёмник диагностики этого хода: nil при выключенном режиме.
func (r *turnRun) diagSink() tooldiag.Sink {
	if r.s.opts.ToolDiag == nil || !tooldiag.Enabled() {
		return nil
	}
	return r.s.opts.ToolDiag
}

// diagEmit — событие хронологии хода: безопасные поля, время UTC.
func (r *turnRun) diagEmit(ev tooldiag.Event) {
	s := r.diagSink()
	if s == nil {
		return
	}
	ev.At = time.Now().UTC()
	if ev.Turn == "" {
		ev.Turn = r.diagID
	}
	s.Emit(ev)
}

// Контекст хода наблюдаем отдельно от запроса и закрытия сервера.
type turnSink struct {
	tooldiag.Sink
	ctx context.Context
}

func (s turnSink) Emit(ev tooldiag.Event) {
	active := s.ctx.Err() == nil
	ev.Active = &active
	s.Sink.Emit(ev)
}
func (r *turnRun) serverSink() tooldiag.Sink {
	sink := r.diagSink()
	if sink == nil {
		return nil
	}
	return turnSink{sink, r.ctx}
}

// Отмена процесса Codex и отключение HTTP-клиента независимы.
func (r *turnRun) observeExecution(ctx context.Context, id string) func() {
	start := time.Now()
	emit := sync.OnceFunc(func() {
		cause := tooldiag.Cause("unknown")
		switch {
		case tooldiag.Deadline(ctx):
			cause = tooldiag.CauseDeadline
		case errors.Is(context.Cause(ctx), errStopped):
			cause = tooldiag.CauseTurn
		case errors.Is(context.Cause(ctx), ErrClosed):
			cause = "app_close"
		}
		r.diagEmit(tooldiag.Event{Call: id, Kind: tooldiag.KindCancel, Phase: "execution", Cause: cause, Since: time.Since(start)})
	})
	stop := context.AfterFunc(ctx, emit)
	return func() {
		if !stop() || ctx.Err() != nil {
			emit()
		}
	}
}
