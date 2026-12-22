// Package scheduler распределяет места локальных стендов между прогонами.
package scheduler

import (
	"context"
	"slices"
	"sync"
)

type Scheduler struct {
	mu     sync.Mutex
	stands map[string]*stand
}

type stand struct {
	limit, active int
	last          string
	hasLast       bool
	order         []string
	queues        map[string][]*request
}

type request struct {
	ctx      context.Context
	ready    chan struct{}
	granted  bool
	admitted func()
}

func New() *Scheduler {
	return &Scheduler{stands: make(map[string]*stand)}
}

// Вызывается под блокировкой планировщика.
func (s *Scheduler) lookup(key string) *stand {
	if s.stands[key] == nil {
		s.stands[key] = &stand{limit: 1, queues: make(map[string][]*request)}
	}
	return s.stands[key]
}

// SetLimit меняет предел без вытеснения уже допущенных запросов.
func (s *Scheduler) SetLimit(key string, limit int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.lookup(key)
	st.limit = max(1, limit)
	st.dispatch()
}

// Acquire передаёт вызывающему право однократно вернуть место.
// После допуска отмена контекста сама по себе место не освобождает.
func (s *Scheduler) Acquire(ctx context.Context, key, runID string, onWait func()) (func(), error) {
	s.mu.Lock()
	st := s.lookup(key)
	r := &request{ctx: ctx, ready: make(chan struct{})}
	st.enqueue(runID, r)
	if !r.granted {
		s.mu.Unlock()
		if onWait != nil && ctx.Err() == nil {
			onWait()
		}
		select {
		case <-r.ready:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if !r.granted {
			st.remove(runID, r)
			s.mu.Unlock()
			return nil, ctx.Err()
		}
	}
	s.mu.Unlock()
	return sync.OnceFunc(func() { s.mu.Lock(); defer s.mu.Unlock(); st.active--; st.dispatch() }), nil
}
func (st *stand) enqueue(runID string, r *request) {
	if len(st.queues[runID]) == 0 {
		st.order = append(st.order, runID)
	}
	st.queues[runID] = append(st.queues[runID], r)
	st.dispatch()
}

func (st *stand) remove(id string, r *request) {
	q := st.queues[id]
	i := slices.Index(q, r)
	if i < 0 {
		return
	}
	q = slices.Delete(q, i, i+1)
	if len(q) > 0 {
		st.queues[id] = q
		return
	}
	delete(st.queues, id)
	j := slices.Index(st.order, id)
	st.order = slices.Delete(st.order, j, j+1)
}

// В очереди каждый ожидающий прогон встречается ровно один раз.
func (st *stand) dispatch() {
	for st.active < st.limit && len(st.order) > 0 {
		id := st.order[0]
		// Последний получатель мог встать в очередь до появления конкурента.
		if len(st.order) > 1 && st.hasLast && id == st.last {
			st.order = append(st.order[1:], id)
			id = st.order[0]
		}
		r := st.queues[id][0]
		st.remove(id, r)
		if r.ctx.Err() != nil {
			continue
		}
		if len(st.queues[id]) > 0 {
			st.order = append(st.order[1:], id)
		}
		st.last, st.hasLast = id, true
		st.active++
		r.granted = true
		if r.admitted != nil {
			r.admitted()
		}
		close(r.ready)
	}
}
