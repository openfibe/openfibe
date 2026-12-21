package timing

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

type event struct {
	Span
	Sequence uint64    `json:"seq"`
	At       time.Time `json:"at"`
	OffsetMS int64     `json:"offset_ms"`
	Run      string    `json:"run"`
	Role     string    `json:"role"`
	Index    int       `json:"index"`
	Attempt  int       `json:"attempt"`
	Outcome  string    `json:"outcome,omitempty"`
}

type journal struct {
	queue chan event
	done  chan struct{}
	lost  atomic.Bool
}

func (j *journal) status() string {
	if j.lost.Load() {
		return "partial"
	}
	return "timing.jsonl"
}

func (j *journal) add(e event) {
	if j.lost.Load() {
		return
	}
	select {
	case j.queue <- e:
	default:
		j.lost.Store(true)
	}
}

func (j *journal) close() {
	if j.queue != nil {
		close(j.queue)
		<-j.done
	}
}

// EnableLog создаёт только новый файл. Никаких имён файлов и аргументов агента.
func (r *Recorder) EnableLog(dir string) {
	if os.Getenv("OPENFIBE_SWARM_DIAGNOSTICS") != "1" || r.log != nil {
		return
	}
	j := &journal{}
	r.log = j
	if err := os.MkdirAll(dir, 0700); err != nil {
		j.lost.Store(true)
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "timing.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		j.lost.Store(true)
		return
	}
	j.queue = make(chan event, 256)
	j.done = make(chan struct{})
	go func() {
		defer close(j.done)
		defer func() {
			if f.Close() != nil {
				j.lost.Store(true)
			}
		}()
		left := 16 << 20
		for e := range j.queue {
			b, err := json.Marshal(e)
			if err != nil || len(b)+1 > left {
				j.lost.Store(true)
				return
			}
			b = append(b, '\n')
			if _, err = f.Write(b); err != nil {
				j.lost.Store(true)
				return
			}
			left -= len(b)
		}
	}()
}
