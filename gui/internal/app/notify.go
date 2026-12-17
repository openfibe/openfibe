package app

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
)

// EventOpenChat — имя события окна: открыть вкладку диалога (щелчок по уведомлению).
const EventOpenChat = "fibe:open-chat"

// NotificationsKey — ключ ui_state: false выключает уведомления (экран настроек, 5.9).
const NotificationsKey = "notifications"

// Note — системное уведомление о диалоге; Key различает события, чтобы повтор не
// сообщался дважды.
type Note struct {
	Session string
	Title   string
	Body    string
	Key     string
}

// NoteFor — о чём сообщить по событию ev (desktop-app «Уведомления»): конец хода,
// вопрос, решение о команде, предложение и конец прогона. Текст — без кода и
// вывода команд: только что случилось. Title заполняет Notify.
func NoteFor(ev chat.Event) (Note, bool) {
	n := Note{Session: ev.SessionID}
	switch {
	case ev.Kind == chat.EventTurn && ev.Turn != nil:
		switch ev.Turn.State {
		case history.TurnDone:
			n.Body = "The turn is finished"
		case history.TurnLimit:
			n.Body = "The turn stopped at the step limit"
		case history.TurnFailed:
			n.Body = "The turn failed"
			if reason := []rune(strings.TrimSpace(ev.Turn.Reason)); len(reason) > 0 {
				n.Body += ": " + string(reason[:min(120, len(reason))])
			}
		default:
			// Остановку пользователь видел сам; оборванный ход — после перезапуска.
			return Note{}, false
		}
		n.Key = fmt.Sprintf("turn:%s:%d:%s", ev.SessionID, ev.Turn.Number, ev.Turn.State)
	case ev.Kind == chat.EventPending && ev.Pending != nil:
		switch ev.Pending.Kind {
		case history.PendingQuestion:
			n.Body = "A question is waiting for your answer"
		case history.PendingCommand:
			n.Body = "A command is waiting for your decision"
		case history.PendingSwarm:
			n.Body = "A swarm run is waiting for your confirmation"
		case history.PendingFetch: // адрес в текст не идёт: в нём может быть что угодно
			n.Body = "Reading a web page is waiting for your decision"
		default:
			return Note{}, false
		}
		n.Key = fmt.Sprintf("pending:%s:%d", ev.SessionID, ev.Pending.ID)
	case ev.Kind == chat.EventRun && ev.Run != nil:
		switch ev.Run.State {
		case history.RunFinished:
			n.Body = "The swarm run is finished"
		case history.RunFailed:
			n.Body = "The swarm run failed"
		case history.RunInterrupted:
			n.Body = "The swarm run stopped"
		default:
			return Note{}, false
		}
		n.Key = fmt.Sprintf("run:%s:%d:%s", ev.SessionID, ev.Run.ID, ev.Run.State)
	default:
		return Note{}, false
	}
	return n, true
}

// maxTitle — сколько знаков названия диалога идёт в заголовок уведомления.
const maxTitle = 60

var codeRe = regexp.MustCompile("(?s)```.*?```|`[^`\n]*`")

// noteTitle — название диалога без кода в обратных кавычках, не длиннее maxTitle.
func noteTitle(title string) string {
	t := strings.Join(strings.Fields(codeRe.ReplaceAllString(title, "…")), " ")
	if t == "" {
		return "OpenFibe"
	}
	if r := []rune(t); len(r) > maxTitle {
		return string(r[:maxTitle]) + "…"
	}
	return t
}

// NotifyDeps — окно и система для Notify.
type NotifyDeps struct {
	Focused func() bool                                 // окно в фокусе и не свёрнуто
	Enabled func(ctx context.Context) bool              // уведомления не выключены
	Title   func(ctx context.Context, id string) string // название диалога
	Send    func(Note) error
	Log     func(msg string)
}

// Notify сообщает о событиях sub, пока окно не в фокусе. Колбэк подписки зовётся
// под замком диалога, поэтому событие сразу сводится к Note, а название, проверки
// и отправка — в своей горутине. Сбой отправки пишется в журнал один раз.
func Notify(sub Subscriber, d NotifyDeps) (stop func()) {
	seen := map[string]bool{}
	logged := false
	p := startPipe(func(n Note) {
		ctx := context.Background()
		if seen[n.Key] || d.Focused() || !d.Enabled(ctx) {
			return
		}
		seen[n.Key] = true
		n.Title = noteTitle(d.Title(ctx, n.Session))
		if err := d.Send(n); err != nil && !logged {
			logged = true
			d.Log(fmt.Sprintf("send notification: %v", err))
		}
	})
	cancel := sub.Subscribe(func(ev chat.Event) {
		if n, ok := NoteFor(ev); ok {
			p.push(n)
		}
	})
	return func() {
		cancel()
		p.close()
	}
}

// NotificationsOn — уведомления не выключены в ui_state (по умолчанию включены).
func NotificationsOn(ctx context.Context, ui UIStore) bool {
	raw, err := ui.UI(ctx, NotificationsKey)
	if err != nil || raw == nil {
		return true
	}
	var on bool
	if json.Unmarshal(raw, &on) != nil {
		return true
	}
	return on
}
