// Package timing измеряет пересекающиеся действия роя без содержимого запросов.
package timing

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"
	"time"
)

// Span хранит только метаданные для сопоставления действий.
type Span struct {
	ID      uint64 `json:"id"`
	Parent  uint64 `json:"parent,omitempty"`
	Phase   string `json:"phase"`
	StartMS int64  `json:"start_ms"`
}

type Actor struct {
	Role         string            `json:"role"`
	Index        int               `json:"index,omitempty"`
	Attempt      int               `json:"attempt"`
	Active       []Span            `json:"active,omitempty"`
	TotalMS      map[string]int64  `json:"total_ms,omitempty"`
	LastRequest  *int64            `json:"last_request_ms,omitempty"`
	LastResponse *int64            `json:"last_response_ms,omitempty"`
	Outcomes     map[string]string `json:"outcomes,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
}

type Summary struct {
	Version   int       `json:"version"`
	StartedAt time.Time `json:"started_at"`
	ElapsedMS int64     `json:"elapsed_ms"`
	Profile   string    `json:"profile,omitempty"`
	Model     string    `json:"model,omitempty"`
	Source    string    `json:"source,omitempty"`
	Limit     int       `json:"limit,omitempty"`
	Requested int       `json:"requested,omitempty"`
	Busy      int       `json:"busy"`
	Waiting   int       `json:"waiting"`
	Actors    []Actor   `json:"actors,omitempty"`
	Log       string    `json:"log,omitempty"`
	Partial   bool      `json:"partial,omitempty"`
}

type measurement struct {
	Actor
	starts map[string]int64
}

type Recorder struct {
	mu        sync.Mutex
	now       func() time.Time
	summary   Summary
	agents    []*measurement
	seq       uint64
	updates   chan struct{}
	delivered chan struct{}
	log       *journal
	closed    bool
}

type key struct{}
type scope struct {
	r      *Recorder
	m      *measurement
	parent uint64
}

func New(ctx context.Context, now func() time.Time, sink func(*Summary)) (context.Context, *Recorder) {
	if now == nil {
		now = time.Now
	}
	r := &Recorder{now: now, summary: Summary{Version: 1, StartedAt: now()}}
	if sink != nil {
		r.updates = make(chan struct{}, 1)
		r.delivered = make(chan struct{})
		go func() {
			defer close(r.delivered)
			for range r.updates {
				sink(r.Snapshot())
			}
		}()
	}
	return Agent(context.WithValue(ctx, key{}, scope{r: r}), "run", 0), r
}

func From(ctx context.Context) *Recorder { s, _ := ctx.Value(key{}).(scope); return s.r }

// Agent разделяет повторные попытки одной роли.
func Agent(ctx context.Context, role string, index int) context.Context {
	s, _ := ctx.Value(key{}).(scope)
	r := s.r
	if r == nil {
		return ctx
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ctx
	}
	n := 1
	for _, a := range r.agents {
		if a.Role == role && a.Index == index {
			n++
		}
	}
	s.m = &measurement{Actor: Actor{Role: role, Index: index, Attempt: n, Outcomes: map[string]string{}, TotalMS: map[string]int64{}}, starts: map[string]int64{}}
	r.agents = append(r.agents, s.m)
	return context.WithValue(ctx, key{}, s)
}

func (r *Recorder) Pool(profile, model, source string, limit, requested int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.summary.Profile, r.summary.Model, r.summary.Source = profile, model, source
	r.summary.Limit, r.summary.Requested = limit, requested
	r.notify()
}

func (r *Recorder) Snapshot() *Summary {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshot()
}

func (r *Recorder) snapshot() *Summary {
	out := r.summary
	if !r.closed {
		out.ElapsedMS = r.now().Sub(out.StartedAt).Milliseconds()
	}
	if r.log != nil {
		out.Log = r.log.status()
	}
	for _, m := range r.agents {
		a := m.Actor
		a.Outcomes = maps.Clone(m.Outcomes)
		a.Active = append([]Span(nil), m.Active...)
		a.TotalMS = map[string]int64{}
		for k, d := range m.TotalMS {
			a.TotalMS[k] = d
		}
		for k, start := range m.starts {
			a.TotalMS[k] += out.ElapsedMS - start
			switch k {
			case "slot":
				out.Busy++
			case "waiting_slot":
				out.Waiting++
			}
		}
		out.Actors = append(out.Actors, a)
	}
	return &out
}

// Begin возвращает дочерний контекст и идемпотентное завершение интервала.
func Begin(ctx context.Context, phase string) (context.Context, func(string)) {
	s, _ := ctx.Value(key{}).(scope)
	r, m := s.r, s.m
	if r == nil {
		return ctx, func(string) {}
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ctx, func(string) {}
	}
	ms := r.now().Sub(r.summary.StartedAt).Milliseconds()
	span := Span{ID: r.seq + 1, Parent: s.parent, Phase: phase, StartMS: ms}
	if phase == "request" {
		m.LastRequest = &ms
	}
	if _, open := m.starts[phase]; !open {
		m.starts[phase] = ms
	}
	m.Active = append(m.Active, span)
	r.record(m, span, ms, "")
	r.mu.Unlock()
	s.parent = span.ID
	return context.WithValue(ctx, key{}, s), func(outcome string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.closed {
			return
		}
		for i, v := range m.Active {
			if v.ID != span.ID {
				continue
			}
			end := r.now().Sub(r.summary.StartedAt).Milliseconds()
			if ctx.Err() != nil {
				outcome = Result(ctx, ctx.Err())
			}
			if phase == "request" && outcome == "ok" {
				m.LastResponse = &end
			}
			m.Active = append(m.Active[:i], m.Active[i+1:]...)
			last := true
			for _, a := range m.Active {
				if a.Phase == phase {
					last = false
					break
				}
			}
			if last {
				m.TotalMS[phase] += end - m.starts[phase]
				delete(m.starts, phase)
			}
			m.Outcomes[phase] = outcome
			if phase != "slot" || m.Outcome == "" || outcome != "ok" {
				m.Outcome = outcome
			}
			r.record(m, span, end, outcome)
			return
		}
	}
}

func Result(ctx context.Context, err error) string {
	switch ctx.Err() {
	case context.Canceled:
		return "cancelled"
	case context.DeadlineExceeded:
		return "timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if err != nil {
		return "error"
	}
	return "ok"
}

// Completed учитывает таймаут и отказ, которые исполнитель возвращает без ошибки.
func Completed(ctx context.Context, err error, timeout, failed bool) string {
	if ctx.Err() != nil {
		return Result(ctx, err)
	}
	if timeout {
		return "timeout"
	}
	if failed && err == nil {
		return "error"
	}
	return Result(ctx, err)
}

// notify объединяет обновления. Доставляет снимки одна горутина без замка рекордера.
func (r *Recorder) notify() {
	select {
	case r.updates <- struct{}{}:
	default:
	}
}

func (r *Recorder) record(m *measurement, s Span, ms int64, outcome string) {
	r.seq++
	if r.log != nil {
		r.log.add(event{Span: s, Sequence: r.seq, At: r.summary.StartedAt.Add(time.Duration(ms) * time.Millisecond).UTC(), OffsetMS: ms, Outcome: outcome, Role: m.Role, Index: m.Index, Attempt: m.Attempt, Run: strconv.FormatInt(r.summary.StartedAt.UnixNano(), 36)})
	}
	r.notify()
}

func (r *Recorder) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	r.summary.ElapsedMS = r.now().Sub(r.summary.StartedAt).Milliseconds()
	for _, a := range r.agents {
		if len(a.Active) > 0 {
			r.summary.Partial = true
			for k, start := range a.starts {
				a.TotalMS[k] += r.summary.ElapsedMS - start
				a.Outcomes[k] = "interrupted"
			}
			clear(a.starts)
			a.Active = nil
			a.Outcome = "interrupted"
		}
	}
	j := r.log
	r.mu.Unlock()
	if j != nil {
		j.close()
	}
	if r.updates != nil {
		r.notify()
		close(r.updates)
		<-r.delivered
	}
}
