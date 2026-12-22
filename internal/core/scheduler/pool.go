package scheduler

import (
	"context"
	"crypto/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
)

// Pool объединяет профили одного адреса в пределах приложения.
type Pool struct {
	mu sync.Mutex

	seq    uint64
	stands map[string]*resource
}
type resource struct {
	slots    stand
	version  uint64
	model    string
	profiles map[*Session]map[string]config.Profile
	limit    int
}
type Session struct {
	closed bool
	pool   *Pool
	prefix string
	id     string
	notify func(Sample)
	wake   chan struct{}
	done   chan struct{}

	history []Sample
	current map[string]Sample
}
type Sample struct {
	Stand, Role, State     string
	Request                uint64
	Waiting, Active, Limit int
	Time                   time.Time
}
type sessionKey struct{}

func NewPool() *Pool { return &Pool{stands: make(map[string]*resource)} }
func (p *Pool) Start(ctx context.Context, id string, notify func(Sample)) (context.Context, *Session) {
	s := &Session{prefix: rand.Text()[:10], pool: p, id: id, notify: notify, current: make(map[string]Sample)}
	if notify != nil {
		s.wake = make(chan struct{}, 1)
		s.done = make(chan struct{})
		go s.publish()
	}
	return context.WithValue(ctx, sessionKey{}, s), s
}
func From(ctx context.Context) *Session { s, _ := ctx.Value(sessionKey{}).(*Session); return s }
func key(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if n, err := strconv.ParseUint(port, 10, 16); err == nil {
		port = strconv.FormatUint(n, 10)
	}
	if port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		port = ""
	}
	if port != "" {
		host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/")
}
func (s *Session) Probe(prof config.Profile) func(string) {
	if s == nil || prof.Lane == config.LanePaid {
		return func(string) {}
	}
	p := s.pool
	p.mu.Lock()
	if s.closed {
		p.mu.Unlock()
		return func(string) {}
	}
	// Опрос удерживает версию стенда до завершения сессии.
	r := p.resource(key(prof.BaseURL), prof.Model)
	if r.profiles[s] == nil {
		r.profiles[s] = make(map[string]config.Profile)
	}
	p.seq++
	seq := p.seq
	p.mu.Unlock()
	return func(model string) { s.register(prof, seq, model) }
}
func (s *Session) register(prof config.Profile, seq uint64, model string) string {
	p := s.pool
	k := key(prof.BaseURL)
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.closed {
		return k
	}
	r := p.resource(k, prof.Model)
	if seq > r.version && model != "" {
		r.version, r.model = seq, model
	}
	if r.profiles[s] == nil {
		r.profiles[s] = make(map[string]config.Profile)
	}
	first := len(r.profiles[s]) == 0
	old := r.limit
	r.profiles[s][prof.Name] = prof
	p.resize(k, r)
	if first && old == r.limit {
		s.record(k, 0, "", "limit", 0, 0)
	}
	return k
}
func (p *Pool) resize(k string, r *resource) {
	limit := 0
	for _, profiles := range r.profiles {
		for _, prof := range profiles {
			n := prof.Models[r.model].OptimalJobs
			if n <= 0 {
				n = max(1, prof.OptimalJobs)
			}
			if limit == 0 || n < limit {
				limit = n
			}
		}
	}
	if limit != r.limit {
		r.limit = limit
		r.slots.limit = limit
		for s := range r.profiles {
			if len(r.profiles[s]) > 0 {
				s.record(k, 0, "", "limit", 0, 0)
			}
		}
	}
	r.slots.dispatch()
}
func (s *Session) Close() {
	p := s.pool
	p.mu.Lock()
	if !s.closed {
		s.closed = true
		for k, r := range p.stands {
			delete(r.profiles, s)
			for _, w := range r.slots.queues[s.id] {
				close(w.ready)
			}
			if len(r.slots.queues[s.id]) > 0 {
				for len(r.slots.queues[s.id]) > 0 {
					r.slots.remove(s.id, r.slots.queues[s.id][0])
				}
			}
			p.prune(k, r)
		}
		if s.wake != nil {
			close(s.wake)
		}
	}
	p.mu.Unlock()
	if s.done != nil {
		<-s.done
	}
}
func (s *Session) History() []Sample {
	if s == nil {
		return nil
	}
	s.pool.mu.Lock()
	defer s.pool.mu.Unlock()
	return append([]Sample(nil), s.history...)
}

// События одного стенда публикуются в порядке изменения счётчиков.
// Получатель только ставит их в очередь и не обращается к Pool.
func (s *Session) record(k string, id uint64, role, state string, w, a int) {
	v := s.current[k]
	if v.Stand == "" {
		v.Stand = "stand-" + s.prefix + "-" + strconv.Itoa(len(s.current)+1)
	}
	v.Role, v.State, v.Request, v.Time = role, state, id, time.Now()
	v.Waiting += w
	v.Active += a
	v.Limit = s.pool.stands[k].limit
	s.current[k] = v
	s.history = append(s.history, v)
	if s.notify != nil {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
}
func (s *Session) Transport(prof config.Profile, role string, base http.RoundTripper) http.RoundTripper {
	if s == nil || prof.Kind != config.KindLocalStand || prof.Lane == config.LanePaid {
		return base
	}
	k := s.register(prof, 0, "")
	p := s.pool
	return Transport{Base: base, Acquire: func(ctx context.Context) (func(), error) {
		p.mu.Lock()
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return nil, err
		}
		if s.closed {
			p.mu.Unlock()
			return nil, context.Canceled
		}
		p.seq++
		id := p.seq
		r := p.stands[k]
		waiting := 0
		w := &request{ctx: ctx, ready: make(chan struct{}), admitted: func() { s.record(k, id, role, "active", -waiting, 1) }}
		r.slots.enqueue(s.id, w)
		if !w.granted {
			waiting = 1
			s.record(k, id, role, "waiting", 1, 0)
			p.mu.Unlock()
			select {
			case <-ctx.Done():
			case <-w.ready:
			}
			p.mu.Lock()
			if !w.granted {
				r.slots.remove(s.id, w)
				if !s.closed {
					s.record(k, id, role, "cancelled", -1, 0)
				}
				p.mu.Unlock()
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, context.Canceled
			}
		}
		p.mu.Unlock()
		return sync.OnceFunc(func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if !s.closed {
				s.record(k, id, role, "done", 0, -1)
			}
			r.slots.active--
			p.prune(k, r)
		}), nil
	}}
}

// Один читатель сохраняет порядок и вызывает подписчика вне блокировки.
func (s *Session) publish() {
	defer close(s.done)
	i := 0
	for range s.wake {
		s.pool.mu.Lock()
		batch := s.history[i:]
		i = len(s.history)
		s.pool.mu.Unlock()
		for _, sample := range batch {
			s.notify(sample)
		}
	}
}

func (p *Pool) resource(k, model string) *resource {
	if p.stands[k] == nil {
		p.stands[k] = &resource{model: model, profiles: make(map[*Session]map[string]config.Profile), slots: stand{queues: make(map[string][]*request)}}
	}
	return p.stands[k]
}
func (p *Pool) prune(k string, r *resource) {
	if len(r.profiles) == 0 && r.slots.active == 0 {
		delete(p.stands, k)
		return
	}
	p.resize(k, r)
}
