// Package app — привязка ядра к окну приложения (add-gui, design §2, §10): корень
// композиции, методы для фронтенда и пересылка событий диалогов. От Wails не зависит:
// окно подключает его через main.go.
package app

import (
	"encoding/json"
	"fmt"
	"sync"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// EventChat — имя события окна, которым приходят события диалогов.
const EventChat = "fibe:chat"

// Subscriber — подписка на события диалогов (chat.Service).
type Subscriber interface {
	Subscribe(fn func(chat.Event)) (cancel func())
}

// Forward пересылает события sub в emit по порядку и не задерживает сервис:
// колбэк Subscribe зовётся под замком диалога, поэтому событие кодируется в JSON
// сразу (указатели в нём могут потом измениться), а emit зовётся из своей
// горутины через неограниченную очередь. Событие, которое не кодируется,
// заменяется событием "error" того же диалога и Seq: окно перечитает диалог.
// stop отписывается, отправляет уже принятое и ждёт горутину.
func Forward(sub Subscriber, emit func(json.RawMessage)) (stop func()) {
	p := startPipe(emit)
	cancel := sub.Subscribe(func(ev chat.Event) { p.push(encode(ev)) })
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			p.close()
		})
	}
}

// errorEvent — замена события, которое не удалось закодировать.
type errorEvent struct {
	SessionID string
	Seq       uint64
	Kind      string
	Notice    string
}

func encode(ev chat.Event) json.RawMessage {
	raw, err := json.Marshal(ev)
	if err != nil {
		raw, _ = json.Marshal(errorEvent{SessionID: ev.SessionID, Seq: ev.Seq, Kind: "error",
			Notice: fmt.Sprintf("encode %s event: %v", ev.Kind, err)})
	}
	return raw
}

// pipe — неограниченная очередь с одной горутиной-получателем: push не ждёт
// получателя, порядок сохраняется, close отдаёт принятое и ждёт горутину.
type pipe[T any] struct {
	mu     sync.Mutex
	cond   *sync.Cond
	queue  []T
	closed bool
	done   chan struct{}
}

func startPipe[T any](out func(T)) *pipe[T] {
	p := &pipe[T]{done: make(chan struct{})}
	p.cond = sync.NewCond(&p.mu)
	go p.loop(out)
	return p
}

func (p *pipe[T]) push(v T) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.queue = append(p.queue, v)
	p.cond.Signal()
}

func (p *pipe[T]) close() {
	p.mu.Lock()
	p.closed = true
	p.cond.Signal()
	p.mu.Unlock()
	<-p.done
}

func (p *pipe[T]) loop(out func(T)) {
	defer close(p.done)
	for {
		p.mu.Lock()
		for len(p.queue) == 0 && !p.closed {
			p.cond.Wait()
		}
		batch := p.queue
		p.queue = nil
		closed := p.closed
		p.mu.Unlock()
		for _, v := range batch {
			out(v)
		}
		if closed {
			return
		}
	}
}
