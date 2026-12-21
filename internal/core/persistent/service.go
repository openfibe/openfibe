package persistent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/mcpserve"
	"golang.org/x/sys/unix"
)

// Binding фиксирует проверенную связь, включая поколение рабочей копии.
type Binding struct{ Session, Thread, Generation string }

type Backend interface {
	Identify(context.Context, string, string) (Binding, error)
	Invoke(context.Context, Binding, mcpserve.Call) (mcpserve.Result, error)
}

type Status struct {
	Trusted, Verified                                 bool
	Enabled, Listening, Registered, Repair, Automatic bool
	Preview, Version, Problem                         string
	Paired                                            int
}

type state struct {
	Epoch     string
	Automatic map[string]Binding
	Block     string
	Grants    map[string]Binding
}

type pending struct {
	key, thread string
	until       time.Time
}

type clientCall struct {
	session string
	key     string
	cancel  context.CancelFunc
}

type Service struct {
	verified         bool
	startupError     string
	clients          []string
	life, mu         sync.Mutex
	journal          [32]sync.Mutex
	dir, config, exe string
	backend          Backend
	saved            state
	pending          map[string]pending
	active           map[*clientCall]struct{}
	ln               net.Listener
	stop             context.CancelFunc
	lock             *os.File
	wg               sync.WaitGroup
	problem          string
	broken           bool
}

func directory(home string) string { return filepath.Join(home, ".local", "share", "fibe", "mcp") }
func (s *Service) file() string    { return filepath.Join(s.dir, "state.json") }

// New не меняет конфиг и не создаёт каталог до явного включения.
func New(home, codexHome, exe string, b Backend) *Service {
	return newService(home, codexHome, exe, b, nil)
}

// OpenDesktop включает регистрацию только при первом запуске с установленным
// Codex. Пустое сохранённое состояние означает явное отключение.
func OpenDesktop(home, codexHome, exe string, b Backend) *Service {
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	return newService(home, codexHome, exe, b, installedCodex(home, codexHome))
}

func newService(home, codexHome, exe string, b Backend, clients []string) *Service {
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	s := &Service{dir: directory(home), config: filepath.Join(codexHome, "config.toml"), exe: exe, backend: b}
	if !filepath.IsAbs(home) || !filepath.IsAbs(codexHome) || !filepath.IsAbs(exe) {
		s.problem = "check the application and home directories"
		return s
	}
	if len(clients) > 0 {
		helper, err := os.Stat(exe)
		if err != nil || !helper.Mode().IsRegular() {
			s.problem = "check the OpenFibe executable"
			return s
		}
		s.clients = clients
	}
	raw, err := os.ReadFile(s.file())
	if errors.Is(err, os.ErrNotExist) {
		if len(s.clients) > 0 {
			status := s.Status()
			if status.Problem == "" {
				if err := s.enable(status.Version, true); err != nil {
					s.startupError = err.Error()
				}
			}
		}
		return s
	}
	if err != nil || json.Unmarshal(raw, &s.saved) != nil {
		s.saved = state{}
		s.broken = true
		s.problem = "reset unreadable MCP state, then check the Codex registration"
		return s
	}
	if s.saved.Block != "" {
		cfg, e := readConfig(s.config)
		if e != nil || !owned(cfg, s.saved.Block) || (s.saved.Block != block(exe) && s.saved.Block != trustedBlock(exe)) {
			s.problem = "check the registered command and reconnect"
		} else if e = s.listen(); e != nil {
			s.problem = e.Error()
		}
	}
	return s
}

func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, e := readConfig(s.config)
	v := Status{Enabled: s.saved.Block != "", Listening: s.ln != nil, Preview: block(s.exe), Version: digest(raw), Problem: s.problem, Paired: len(s.saved.Grants)}
	if v.Enabled {
		v.Preview = s.saved.Block
	}
	v.Preview = "# " + s.config + "\n" + v.Preview
	v.Automatic = v.Listening && len(s.clients) > 0
	v.Trusted = v.Listening && s.saved.Block == trustedBlock(s.exe) && owned(raw, s.saved.Block)
	v.Verified = v.Automatic && s.verified
	if s.startupError != "" {
		v.Problem = s.startupError
	}
	v.Repair = s.broken
	item, parseErr := entry(raw)
	v.Registered = item != nil
	if e != nil {
		v.Problem = "cannot read Codex settings"
	} else if parseErr != nil {
		v.Problem = parseErr.Error()
	} else if !v.Enabled && item != nil && v.Problem == "" {
		v.Problem = errConflict.Error()
	} else if v.Enabled && !owned(raw, s.saved.Block) {
		v.Problem = errConflict.Error()
	}
	return v
}

func (s *Service) save(v state) error {
	raw, err := json.Marshal(v)
	if err == nil {
		err = replace(s.file(), raw, nil)
	}
	if err != nil {
		return fmt.Errorf("save local MCP state: %w", safeError(err))
	}
	s.saved = v
	return nil
}

func (s *Service) acquire() error {
	if s.lock != nil {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("create private MCP directory: %w", safeError(err))
	}
	info, e := os.Lstat(s.dir)
	if e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("check private MCP directory permissions")
	}
	f, e := os.OpenFile(filepath.Join(s.dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return fmt.Errorf("open local MCP lock: %w", safeError(e))
	}
	if unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		f.Close()
		return errors.New("close the other OpenFibe MCP instance")
	}
	s.lock = f
	return nil
}

func (s *Service) Enable(version string) error { return s.enable(version, false) }
func (s *Service) enable(version string, first bool) error {
	s.life.Lock()
	defer s.life.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startupError = ""
	if s.problem != "" {
		return errors.New(s.problem)
	}
	if s.saved.Block != "" {
		return errConflict
	}
	if err := s.acquire(); err != nil {
		return err
	}
	defer func() {
		if s.ln == nil && s.lock != nil {
			s.lock.Close()
			s.lock = nil
		}
	}()
	if first {
		if _, e := os.Lstat(s.file()); !errors.Is(e, os.ErrNotExist) {
			return errConflict
		}
	}
	raw, e := readConfig(s.config)
	if e != nil || digest(raw) != version {
		return errConflict
	}
	item, e := entry(raw)
	if e != nil || item != nil {
		return errConflict
	}
	part := block(s.exe)
	next := append(bytes.Clone(raw), part...)
	if !owned(next, part) {
		return errConflict
	}
	if e = s.patch(raw, next); e != nil {
		return e
	}
	if e = s.save(state{Block: part}); e != nil {
		return errors.Join(e, s.patch(next, raw))
	}
	if e = s.listen(); e != nil {
		return errors.Join(e, s.save(state{}), s.patch(next, raw))
	}
	return nil
}

func (s *Service) listen() error {
	if err := s.acquire(); err != nil {
		return err
	}
	// Между чтением и захватом блокировки другой экземпляр мог отозвать ключи.
	raw, err := os.ReadFile(s.file())
	var current state
	if err != nil || json.Unmarshal(raw, &current) != nil || current.Block != s.saved.Block {
		return errConflict
	}
	if current.Epoch == "" {
		current.Epoch = fmt.Sprintf("%x", randBytes(16))
		if err := s.save(current); err != nil {
			return err
		}
	}
	s.saved = current
	path := filepath.Join(s.dir, "mcp.sock")
	if st, e := os.Lstat(path); e == nil && st.Mode()&os.ModeSocket != 0 {
		if e = os.Remove(path); e != nil {
			return fmt.Errorf("remove stale MCP socket: %w", safeError(e))
		}
	}
	ln, e := net.Listen("unix", path)
	if e != nil {
		return errors.New("listen on local MCP socket")
	}
	ctx, stop := context.WithCancel(context.Background())
	s.ln, s.stop, s.pending = ln, stop, map[string]pending{}
	s.verified = false
	s.active = map[*clientCall]struct{}{}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() { defer s.wg.Done(); s.serve(ctx, c) }()
		}
	}()
	return nil
}

// Disable сначала отзывает полномочия, даже если команда теперь изменена пользователем.
func (s *Service) Disable() error { return s.shutdown(true) }
func (s *Service) Close() error   { return s.shutdown(false) }
func (s *Service) shutdown(revoke bool) error {
	s.life.Lock()
	defer s.life.Unlock()
	s.mu.Lock()
	var err error
	part := s.saved.Block
	if revoke && (part != "" || s.broken) {
		if err = s.acquire(); err != nil {
			s.mu.Unlock()
			return err
		}
		if s.broken {
			// Никогда не удаляем чужую регистрацию на основании повреждённого файла.
			var v state
			if raw, e := os.ReadFile(s.file()); e == nil && json.Unmarshal(raw, &v) == nil {
				s.saved, s.broken, s.problem = v, false, ""
				if v.Block != "" {
					s.problem = "review the recovered registration and disconnect to revoke it"
				}
				err = errors.New("local MCP state changed: review it and repeat your action")
			}
		}
		if err == nil {
			err = s.save(state{})
			if err != nil && !s.broken {
				// Отсутствие файла означает первый запуск. При нехватке места
				// оставляем пустой файл без полномочий для явного восстановления.
				if e := os.Truncate(s.file(), 0); e == nil {
					s.saved = state{}
					s.broken = true
				} else {
					err = errors.Join(err, fmt.Errorf("revoke stored MCP access: %w", safeError(e)))
				}
			}
		}
		if err == nil {
			s.broken = false
			s.problem = ""
		}
	}
	if s.ln != nil {
		s.stop()
		err = errors.Join(err, s.ln.Close())
		s.ln = nil
	}
	s.pending = nil
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if revoke && part != "" && s.saved.Block == "" {
		s.problem = ""
		if s.broken {
			s.problem = "reset local MCP state before reconnecting"
		}
		raw, e := readConfig(s.config)
		rest, conflict := withoutBlock(raw, part)
		if e != nil || conflict != nil {
			err = errors.Join(err, errConflict)
		} else {
			err = errors.Join(err, s.patch(raw, rest))
		}
	}
	if s.lock != nil {
		err = errors.Join(err, s.lock.Close())
		s.lock = nil
	}
	return err
}

// ErrRejected означает, что вызов не дошёл до исполнения инструмента.
var ErrRejected = errors.New("operation rejected before execution")

// ErrBusy — отказ до исполнения, пока диалог занят.
var ErrBusy = errors.New("wait for the chat to become idle")

var restartCodex = errors.New("restart Codex to reload the OpenFibe connection")
var denied = errors.New("automatic connection unavailable: use manual pairing in OpenFibe settings")

func (s *Service) Pair(ctx context.Context, session, code string) error {
	s.mu.Lock()
	p, ok := s.pending[code]
	s.mu.Unlock()
	if !ok || session == "" || time.Now().After(p.until) {
		return denied
	}
	b, e := s.backend.Identify(ctx, session, p.thread)
	s.mu.Lock()
	defer s.mu.Unlock()
	if e != nil || ctx.Err() != nil || s.ln == nil || s.pending[code] != p || time.Now().After(p.until) {
		return denied
	}
	v := s.saved
	v.Grants = map[string]Binding{}
	for k, g := range s.saved.Grants {
		if g.Session != session && g.Thread != p.thread {
			v.Grants[k] = g
		}
	}
	v.Grants[p.key] = b
	// Подтверждение владельца обновляет закреплённую копию, но не создаёт
	// автоматическую привязку для непроверенного процесса.
	if old, ok := v.Automatic[b.Thread]; ok {
		if old.Session != session {
			return denied
		}
		v.Automatic = maps.Clone(v.Automatic)
		v.Automatic[b.Thread] = b
	}
	if e = s.save(v); e != nil {
		return e
	}
	for a := range s.active {
		if a.session != "" && a.session != session {
			continue
		}
		if _, ok := v.Grants[a.key]; !ok || a.key == p.key {
			a.cancel()
		}
	}
	for k, x := range s.pending {
		if x.thread == p.thread || x.key == p.key {
			delete(s.pending, k)
		}
	}
	return nil
}

func (s *Service) authorize(q request, a *clientCall, epoch string) (Binding, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != "" && epoch != s.saved.Epoch {
		return Binding{}, restartCodex.Error()
	}
	if s.ln == nil || q.Thread == "" || len(q.Thread) > 128 || len(q.Key) != 64 {
		return Binding{}, denied.Error()
	}
	k := digest([]byte(q.Key))
	if b, ok := s.saved.Grants[k]; ok && b.Thread == q.Thread && q.Action != "pair" {
		a.key = k
		s.active[a] = struct{}{}
		return b, ""
	}
	if q.Action != "pair" {
		return Binding{}, denied.Error()
	}
	for code, p := range s.pending {
		if time.Now().After(p.until) || p.key == k {
			delete(s.pending, code)
		}
	}
	if len(s.pending) >= 64 {
		return Binding{}, denied.Error()
	}
	code := fmt.Sprintf("%X", randBytes(6))
	s.pending[code] = pending{k, q.Thread, time.Now().Add(5 * time.Minute)}
	return Binding{}, "enter this code in the original OpenFibe chat settings within five minutes: " + code
}
func randBytes(n int) []byte { b := make([]byte, n); rand.Read(b); return b }

// automatic вызывается только после проверки обоих процессов на Unix-сокете.
// Сеанс находим заново, поколение копии закрепляем при первом подключении.
func (s *Service) automatic(ctx context.Context, q request, epoch string, a *clientCall) (Binding, error) {
	s.mu.Lock()
	allowed := s.ln != nil && epoch != "" && epoch == s.saved.Epoch && q.Thread != "" && len(q.Thread) <= 128 && len(q.Key) == 64
	s.mu.Unlock()
	if !allowed {
		return Binding{}, denied
	}
	b, e := s.backend.Identify(ctx, "", q.Thread)
	if e != nil || b.Thread != q.Thread || b.Session == "" || b.Generation == "" {
		return Binding{}, denied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ln == nil || epoch != s.saved.Epoch || ctx.Err() != nil {
		return Binding{}, denied
	}
	old, exists := s.saved.Automatic[b.Thread]
	if exists && old != b {
		return Binding{}, denied
	}
	if !exists {
		v := s.saved
		v.Automatic = maps.Clone(v.Automatic)
		if v.Automatic == nil {
			v.Automatic = make(map[string]Binding)
		}
		for k, g := range v.Automatic {
			if g.Session == b.Session {
				delete(v.Automatic, k)
			}
		}
		v.Automatic[b.Thread] = b
		if e = s.save(v); e != nil {
			return Binding{}, e
		}
	}
	s.verified = true
	a.session = b.Session
	s.active[a] = struct{}{}
	return b, nil
}
