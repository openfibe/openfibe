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
	f := &forwarder{done: make(chan struct{})}
	f.cond = sync.NewCond(&f.mu)
	cancel := sub.Subscribe(f.push)
	go f.loop(emit)
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			f.mu.Lock()
			f.closed = true
			f.cond.Signal()
			f.mu.Unlock()
			<-f.done
		})
	}
}

type forwarder struct {
	mu     sync.Mutex
	cond   *sync.Cond
	queue  []json.RawMessage
	closed bool
	done   chan struct{}
}

// errorEvent — замена события, которое не удалось закодировать.
type errorEvent struct {
	SessionID string
	Seq       uint64
	Kind      string
	Notice    string
}

func (f *forwarder) push(ev chat.Event) {
	raw, err := json.Marshal(ev)
	if err != nil {
		raw, _ = json.Marshal(errorEvent{SessionID: ev.SessionID, Seq: ev.Seq, Kind: "error",
			Notice: fmt.Sprintf("encode %s event: %v", ev.Kind, err)})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	f.queue = append(f.queue, raw)
	f.cond.Signal()
}

func (f *forwarder) loop(emit func(json.RawMessage)) {
	defer close(f.done)
	for {
		f.mu.Lock()
		for len(f.queue) == 0 && !f.closed {
			f.cond.Wait()
		}
		batch := f.queue
		f.queue = nil
		closed := f.closed
		f.mu.Unlock()
		for _, raw := range batch {
			emit(raw)
		}
		if closed {
			return
		}
	}
}
