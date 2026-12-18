// Package tooldiag — диагностика отмен инструментов (diagnose-tool-context-cancellation):
// типизированные события хронологии вызова MCP-инструмента и их локальный JSONL-журнал.
// Диагностика включается только при OPENFIBE_TOOL_DIAGNOSTICS=1 и не меняет результаты
// инструментов, прав и сроков. В журнале нет содержимого запросов, путей, команд и
// необработанных ошибок — только безопасные поля события; причина исходного инцидента
// из записей не устанавливается: при гонке наблюдений фиксируются наблюдения, а не вывод.
package tooldiag

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// EnvGate — переменная запуска: диагностика включена только при значении "1".
const EnvGate = "OPENFIBE_TOOL_DIAGNOSTICS"

// Enabled — диагностика включена настройкой запуска.
func Enabled() bool { return os.Getenv(EnvGate) == "1" }

// Kind — вид события хронологии.
type Kind string

const (
	// KindCallStart — MCP-вызов принят: свой локальный ID, ход и имя инструмента.
	KindCallStart Kind = "call_start"
	// KindCallEnd — вызов закончился: исход и монотонная длительность.
	KindCallEnd Kind = "call_end"
	// KindPhaseStart — начало этапа; публикуется до завершения этапа.
	KindPhaseStart Kind = "phase_start"
	// KindPhaseEnd — конец этапа; Since — монотонная длительность от начала этапа.
	KindPhaseEnd Kind = "phase_end"
	// KindCancel — замечена отмена: запроса, хода или закрытие сервера.
	KindCancel Kind = "cancel"
	// KindServerClose — сервер вызовов закрыт.
	KindServerClose Kind = "server_close"
	// KindTurnStop — ход остановлен пользователем.
	KindTurnStop Kind = "turn_stop"
	// KindNotice — заметка журнала, в том числе Missed — хронология неполная.
	KindNotice Kind = "notice"
)

// Phase — этап вызова; замечены фактические точки ожидания блокировок на пути вызова.
type Phase string

const (
	// PhaseRepoLock — ожидание и получение замка снимков (snapshot.Repo.mu).
	PhaseRepoLock Phase = "repo_lock"
	// PhaseExcludes — чтение правил исключений.
	PhaseExcludes Phase = "excludes"
	// PhaseSnapshot — итог снимка.
	PhaseSnapshot Phase = "snapshot"
	// PhaseAction — запуск действия после снимка.
	PhaseAction Phase = "action"
)

// Outcome — категоризированный исход этапа или вызова.
type Outcome string

const (
	OutcomeOK        Outcome = "ok"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeError     Outcome = "error"
)

// Cause — категория наблюдаемой отмены; только известные категории, без сырых ошибок.
type Cause string

const (
	// CauseRequest — отменён контекст HTTP-запроса вызова.
	CauseRequest Cause = "request"
	// CauseTurn — отменён контекст хода (остановка хода).
	CauseTurn Cause = "turn"
	// CauseDeadline — истёк срок контекста; это не явная отмена.
	CauseDeadline Cause = "deadline"
	// CauseServerClose — сервер вызовов закрыт.
	CauseServerClose Cause = "server_close"
)

// Event — событие хронологии вызова; только безопасные поля.
type Event struct {
	At      time.Time     `json:"at"`
	Turn    string        `json:"turn,omitempty"`
	Call    string        `json:"call,omitempty"`
	Tool    string        `json:"tool,omitempty"`
	Kind    Kind          `json:"kind"`
	Phase   Phase         `json:"phase,omitempty"`
	Outcome Outcome       `json:"outcome,omitempty"`
	Cause   Cause         `json:"cause,omitempty"`
	Since   time.Duration `json:"since,omitempty"`
	// Missed — хронология неполная: часть событий пропущена ограниченной очередью.
	Dropped uint64 `json:"dropped,omitempty"`
	Active  *bool  `json:"turn_active,omitempty"`
	Missed  bool   `json:"missed,omitempty"`
}

// Sink — узкий приём типизированных событий; подключается конструктором.
type Sink interface {
	Emit(Event)
}

// nopSink — рабочий приёмник, который ничего не пишет: журнал недоступен, но
// вызывающий может предупредить пользователя и продолжить без сбоев.
type nopSink struct{}

func (nopSink) Emit(Event)   {}
func (nopSink) Failed() bool { return true }

// Nop — приёмник без записи.
func Nop() Sink { return nopSink{} }

// NewID создаёт локальный идентификатор без данных клиента.
func NewID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Begin измеряет один этап только для вызовов с диагностикой.
func Begin(ctx context.Context, sink Sink, phase Phase) func(Outcome) {
	turn, call := CallOf(ctx)
	if sink == nil || call == "" {
		return func(Outcome) {}
	}
	t := time.Now()
	ev := Event{Turn: turn, Call: call, Phase: phase, Kind: KindPhaseStart, At: t.UTC()}
	sink.Emit(ev)
	return func(out Outcome) {
		ev.At = time.Now().UTC()
		ev.Since = time.Since(t)
		ev.Kind = KindPhaseEnd
		ev.Outcome = out
		sink.Emit(ev)
	}
}

func Status(ctx context.Context, failed bool) Outcome {
	if ctx.Err() != nil {
		return OutcomeCancelled
	}
	if failed {
		return OutcomeError
	}
	return OutcomeOK
}

func Deadline(ctx context.Context) bool {
	return errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(context.Cause(ctx), context.DeadlineExceeded)
}

type callKey struct{}

type callInfo struct{ turn, call string }

// WithCall кладёт в контекст локальные ID хода и вызова: их можно передать до снимка.
func WithCall(ctx context.Context, turn, call string) context.Context {
	return context.WithValue(ctx, callKey{}, callInfo{turn: turn, call: call})
}

// CallOf читает локальные ID хода и вызова из контекста; "" — их нет.
func CallOf(ctx context.Context) (turn, call string) {
	if c, ok := ctx.Value(callKey{}).(callInfo); ok {
		return c.turn, c.call
	}
	return "", ""
}

// logName — имя файла журнала в каталоге данных приложения.
const logName = "tool-diagnostics.jsonl"

// DefaultPath — журнал по умолчанию: каталог данных пользователя, вне рабочей копии.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "fibe", logName)
}

// SinkFor собирает приёмник по настройке запуска: выключено — nil без ошибки;
// журнал недоступен — рабочий приёмник и ошибка, чтобы вызывающий предупредил
// пользователя и продолжил с прежними результатами инструментов.
func SinkFor(dir string) (Sink, error) {
	if !Enabled() {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Nop(), err
	}
	l, err := NewLogger(filepath.Join(dir, logName))
	if err != nil {
		return nopSink{}, err
	}
	return l, nil
}
