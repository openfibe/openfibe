// Диагностика отмен инструментов (diagnose-tool-context-cancellation) в снимках:
// ожидание и получение каждой блокировки, чтение правил исключений и итог снимка
// помечаются отдельными этапами с ID хода и вызова из контекста.
package snapshot_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/snapshot"
	"github.com/openfibe/openfibe/internal/core/tooldiag"
)

// tdDiag — приёмник типизированных событий: срез и сигнал для детерминированного
// управления порядком из теста.
type tdDiag struct {
	hold   <-chan struct{}
	mu     sync.Mutex
	events []tooldiag.Event
	sig    chan tooldiag.Event
}

func (d *tdDiag) Emit(ev tooldiag.Event) {
	d.mu.Lock()
	d.events = append(d.events, ev)
	d.mu.Unlock()
	select {
	case d.sig <- ev:
	default:
	}
	if ev.Call == "call-1" && ev.Kind == tooldiag.KindPhaseStart && ev.Phase == tooldiag.PhaseExcludes && d.hold != nil {
		<-d.hold
	}
}

func (d *tdDiag) all() []tooldiag.Event {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]tooldiag.Event(nil), d.events...)
}

func (d *tdDiag) forCall(call string) []tooldiag.Event {
	var out []tooldiag.Event
	for _, ev := range d.all() {
		if ev.Call == call {
			out = append(out, ev)
		}
	}
	return out
}

// tdWaitEvent ждёт событие по условию; иначе падает через предел.
func tdWaitEvent(t *testing.T, d *tdDiag, what string, pred func(tooldiag.Event) bool) tooldiag.Event {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		for _, ev := range d.all() {
			if pred(ev) {
				return ev
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("не дождались: %s; события: %+v", what, d.all())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func tdOpenDiag(t *testing.T, project string, d *tdDiag) *snapshot.Repo {
	t.Helper()
	r, err := snapshot.OpenDiag(context.Background(), filepath.Join(t.TempDir(), "snapshots"), project, d)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// tdIndex — позиция этапа в хронологии вызова; -1 если этапа нет.
func tdIndex(evs []tooldiag.Event, kind tooldiag.Kind, phase tooldiag.Phase) int {
	for i, ev := range evs {
		if ev.Kind == kind && ev.Phase == phase {
			return i
		}
	}
	return -1
}

// Сценарий «Хронология вызова»: для вызова видны ожидание и получение блокировки
// снимка, чтение правил исключений и итог снимка; начало каждого этапа — до конца;
// время UTC, длительности монотонные; путей проекта в событиях нет.
func TestSnapshotDiagnosticsPhases(t *testing.T) {
	project := snpProject(t)
	d := &tdDiag{sig: make(chan tooldiag.Event, 16)}
	r := tdOpenDiag(t, project, d)
	ctx := tooldiag.WithCall(context.Background(), "turn-9", "call-9")
	s, err := r.Take(ctx, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Tree == "" {
		t.Fatal("snapshot is empty")
	}
	evs := d.forCall("call-9")
	if len(evs) == 0 {
		t.Fatalf("нет событий вызова: %+v", d.all())
	}
	lockWait := tdIndex(evs, tooldiag.KindPhaseStart, tooldiag.PhaseRepoLock)
	lockGot := tdIndex(evs, tooldiag.KindPhaseEnd, tooldiag.PhaseRepoLock)
	exclStart := tdIndex(evs, tooldiag.KindPhaseStart, tooldiag.PhaseExcludes)
	exclEnd := tdIndex(evs, tooldiag.KindPhaseEnd, tooldiag.PhaseExcludes)
	snapEnd := -1
	for i, ev := range evs {
		if ev.Kind == tooldiag.KindPhaseEnd && ev.Phase == tooldiag.PhaseSnapshot && ev.Outcome == tooldiag.OutcomeOK {
			snapEnd = i
		}
	}
	for _, x := range []struct {
		name string
		i    int
	}{
		{"ожидание блокировки", lockWait}, {"получение блокировки", lockGot},
		{"чтение правил", exclStart}, {"конец правил", exclEnd}, {"итог снимка", snapEnd},
	} {
		if x.i < 0 {
			t.Errorf("нет этапа %q: %+v", x.name, evs)
		}
	}
	if lockWait >= 0 && lockGot >= 0 && lockWait > lockGot {
		t.Errorf("ожидание блокировки %d после получения %d", lockWait, lockGot)
	}
	if exclStart >= 0 && exclEnd >= 0 && exclStart > exclEnd {
		t.Errorf("чтение правил %d после его конца %d", exclStart, exclEnd)
	}
	if lockGot >= 0 && exclStart >= 0 && lockGot > exclStart {
		t.Errorf("правила читались %d до получения блокировки %d", exclStart, lockGot)
	}
	for _, ev := range evs {
		if ev.Turn != "turn-9" {
			t.Errorf("событие без хода: %+v", ev)
		}
		if ev.At.Location() != time.UTC {
			t.Errorf("время %v не UTC", ev.At)
		}
		if ev.Kind == tooldiag.KindPhaseEnd && ev.Since < 0 {
			t.Errorf("отрицательная длительность: %+v", ev)
		}
	}
	raw, err := json.Marshal(evs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), project) {
		t.Errorf("события несут путь проекта: %s", raw)
	}
}

// Сценарий «Отмена запроса»: клиент отменил запрос во время чтения правил, а ход
// активен — действие не запускается, журнал не утверждает тайм-аут клиента, и
// второй запрос успешно завершается: отмена одного не мешает следующим.
func TestSnapshotDiagnosticsCancelOneRequestNextSucceeds(t *testing.T) {
	project := snpProject(t)
	d := &tdDiag{sig: make(chan tooldiag.Event, 16)}
	r := tdOpenDiag(t, project, d)
	hold := make(chan struct{})
	release := sync.OnceFunc(func() { close(hold) })
	defer release()
	d.hold = hold
	ctx1, cancel1 := context.WithCancel(tooldiag.WithCall(context.Background(), "turn-1", "call-1"))
	defer cancel1()
	done := make(chan error, 1)
	go func() {
		_, err := r.Take(ctx1, "", nil)
		done <- err
	}()
	// Отмена приходит, пока первый вызов читает правила исключений.
	tdWaitEvent(t, d, "чтение правил первого вызова", func(ev tooldiag.Event) bool {
		return ev.Call == "call-1" && ev.Kind == tooldiag.KindPhaseStart && ev.Phase == tooldiag.PhaseExcludes
	})
	ctx2 := tooldiag.WithCall(context.Background(), "turn-1", "call-2")
	second := make(chan error, 1)
	go func() { _, err := r.Take(ctx2, "", nil); second <- err }()
	tdWaitEvent(t, d, "ожидание второго вызова", func(ev tooldiag.Event) bool {
		return ev.Call == "call-2" && ev.Phase == tooldiag.PhaseRepoLock && ev.Kind == tooldiag.KindPhaseStart
	})
	cancel1()
	release()
	if err := <-done; err == nil {
		t.Error("отменённый снимок завершился успехом")
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	if next, err := r.Take(tooldiag.WithCall(context.Background(), "turn-1", "call-3"), "", nil); err != nil || next.Tree == "" {
		t.Fatalf("следующий снимок: %v", err)
	}
	// У отменённого вызова итог — не успех, и действие не запускалось.
	for _, ev := range d.forCall("call-1") {
		if ev.Phase == tooldiag.PhaseAction || ev.Kind == tooldiag.KindPhaseEnd && ev.Phase == tooldiag.PhaseSnapshot && ev.Outcome == tooldiag.OutcomeOK {
			t.Errorf("отменённый вызов завершил этап: %+v", d.forCall("call-1"))
		}
		if ev.Kind == tooldiag.KindCancel && ev.Cause != tooldiag.CauseRequest && ev.Cause != tooldiag.CauseTurn {
			t.Errorf("отмена названа %q: тайм-аут клиента не установлен", ev.Cause)
		}
	}
	// Хронология второго вызова полная.
	evs2 := d.forCall("call-2")
	if tdIndex(evs2, tooldiag.KindPhaseStart, tooldiag.PhaseRepoLock) < 0 {
		t.Errorf("второй вызов без ожидания блокировки: %+v", evs2)
	}
	ok := false
	for _, ev := range evs2 {
		if ev.Kind == tooldiag.KindPhaseEnd && ev.Phase == tooldiag.PhaseSnapshot && ev.Outcome == tooldiag.OutcomeOK {
			ok = true
		}
	}
	if !ok {
		t.Errorf("второй вызов без успешного итога: %+v", evs2)
	}
}
