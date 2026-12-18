package tooldiag

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// Пределы журнала: объём файла, число ротаций и глубина очереди. Дисковые
// операции выполняет отдельная рутина; Emit не ждёт диск и не блокируется под
// замками вызова. Пропущенные события учитываются отметкой Missed.
const (
	maxFileSize = 1 << 20 // 1 МБ на файл
	maxRotated  = 3       // плюс сам файл: не больше 4 файлов и 4 МБ всего
	queueSize   = 512
)

// Logger — локальный JSONL-журнал с ограниченной ротацией и неблокирующей очередью.
type Logger struct {
	guard  sync.RWMutex
	closed bool
	path   string

	f      *os.File
	size   int64
	q      chan Event
	done   chan struct{}
	once   sync.Once
	miss   atomic.Uint64
	failed atomic.Bool
	err    error
}

// NewLogger открывает журнал в path (файл 0600) и запускает запись.
func NewLogger(path string) (*Logger, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	size := st.Size()
	l := &Logger{path: path, f: f, size: size, q: make(chan Event, queueSize), done: make(chan struct{})}
	go l.run()
	return l, nil
}

// Emit ставит событие в очередь, не дожидаясь диска; при переполнении событие
// пропускается, а пропуски учитываются отметкой неполной хронологии.
func (l *Logger) Emit(ev Event) {
	l.guard.RLock()
	defer l.guard.RUnlock()
	if l.closed {
		return
	}
	select {
	case l.q <- ev:
	default:
		l.miss.Add(1)
	}
}

func (l *Logger) Failed() bool { return l.failed.Load() }

func (l *Logger) run() {
	defer close(l.done)
	for ev := range l.q {
		if n := l.miss.Swap(0); n > 0 {
			l.write(Event{At: time.Now().UTC(), Kind: KindNotice, Missed: true, Dropped: n})
		}
		l.write(ev)
	}
	if n := l.miss.Swap(0); n > 0 {
		l.write(Event{At: time.Now().UTC(), Kind: KindNotice, Missed: true, Dropped: n})
	}
}

func (l *Logger) write(ev Event) {
	if l.Failed() {
		return
	}
	if err := l.appendEvent(ev); err != nil {
		l.err = err
		l.failed.Store(true)
	}
}

func (l *Logger) appendEvent(ev Event) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if l.size+int64(len(raw)) > maxFileSize {
		if err := l.rotate(); err != nil {
			return err
		}
	}
	n, err := l.f.Write(raw)
	l.size += int64(n)
	return err
}

func (l *Logger) rotName(i int) string { return fmt.Sprintf("%s.%d", l.path, i) }

func (l *Logger) rotate() error {
	err := l.f.Close()
	l.f = nil
	if err != nil {
		return err
	}
	for i := maxRotated; i >= 1; i-- {
		prev := l.path
		if i > 1 {
			prev = l.rotName(i - 1)
		}
		if err := os.Rename(prev, l.rotName(i)); err != nil && !(i > 1 && os.IsNotExist(err)) {
			return err
		}
	}
	l.f, err = os.OpenFile(l.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	l.size = 0
	return err
}

// Close дожидается очереди и закрывает файл.
func (l *Logger) Close() error {
	l.once.Do(func() {
		l.guard.Lock()
		l.closed = true
		close(l.q)
		l.guard.Unlock()
		<-l.done
		if l.f != nil {
			l.err = errors.Join(l.err, l.f.Close())
		}
	})
	return l.err
}
