// Единый контракт измерения расхода попыток (изменение complete-token-accounting):
// намерение отправки фиксируется до транспорта с уникальным ID, владельцем, ролью,
// моделью и полосой; отправка подтверждается на границе транспорта; наблюдения
// usage несут ID события, версию и семантику дельты или снимка, каждое поле —
// указателем, чтобы неизвестное значение отличалось от явного нуля.
// Зависимости внедряются вручную: адаптеры получают UsageSink, ядро — приёмник.
// DurableLedger добавляет устойчивый журнал: состояние попытки пишется до
// публикации прогресса, ошибки записи сообщаются явно, восстановление закрывает
// осиротевшие попытки причиной interruption.
package executor

import (
	"crypto/rand"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/config"
	"slices"
	"sync"
)

// Band — полоса вызова: бесплатная (default_local) или платная (quality).
type Band string

const (
	BandFree Band = "free"
	BandPaid Band = "paid"
)

// Gap — причина, по которой расход попытки остался неполным: пропуск
// отражается отдельно от известных значений и никогда не заменяется нулём.
type Gap string

const (
	// GapCancelled — запрос отменён до ответа; usage не получен.
	GapCancelled Gap = "cancelled"
	// GapTimedOut — истёк срок запроса; usage не получен.
	GapTimedOut Gap = "timed_out"
	// GapStreamBroken — поток оборвался до финала.
	GapStreamBroken Gap = "stream_broken"
	// GapAPIError — сервис ответил ошибкой; часть полей usage могла не прийти.
	GapAPIError Gap = "api_error"
	// GapContentUnparsable — ответ разобран не был, usage при этом сохранено.
	GapContentUnparsable Gap = "content_unparsable"
	// GapInterrupted — процесс завершился между намерением и подтверждением.
	GapInterrupted Gap = "interruption"
	// GapOpaqueCLI — итог CLI не даёт границ запросов (Claude/Codex скрытые вызовы).
	GapOpaqueCLI Gap = "opaque_cli"
	// GapNotSent — намерение не подтверждено транспортом (отмена до отправки).
	GapNotSent Gap = "not_sent"
)

// UsageSemantics — способ подсчёта по observation: дельта за шаг или снимок
// итога запроса. Дубли дельты схлопываются по ID события, снимки заменяются
// по версии в пределах запроса; сравнение численных значений дублями не является.
type UsageSemantics string

const (
	UsageDelta    UsageSemantics = "delta"
	UsageSnapshot UsageSemantics = "snapshot"
)

// UsageFields — доступные части usage одной попытки; nil поля — значение
// неизвестно, &0 — явный ноль. InputTokens — общий вход вместе с кэшем.
type UsageFields struct {
	InputTokens              *int // общий вход вместе с кэшем
	CacheReadInputTokens     *int
	CacheCreationInputTokens *int
	OutputTokens             *int
}

// Observation — полученное от транспорта наблюдение расхода попытки: ID
// события (ключ дедупликации дельты), версия (ключ снимка) и семантика.
// Inexact отмечает источник с ограниченной видимостью счётчиков (скрытые
// повторы CLI, сводные итоги): точность передаётся независимо от полноты.
type Observation struct {
	Reply     string // граница наблюдаемого ответа CLI
	Summary   bool
	EventID   string
	Version   int
	Semantics UsageSemantics
	Usage     UsageFields
	// Inexact — счётчики источника не вполне точны (скрытые обращения, сводный итог).
	Inexact bool
}

// HasAny сообщает, пришло ли наблюдение хотя бы с одним известным полем.
func (o Observation) HasAny() bool {
	return o.Usage.InputTokens != nil || o.Usage.CacheReadInputTokens != nil ||
		o.Usage.CacheCreationInputTokens != nil || o.Usage.OutputTokens != nil
}

// Completeness — полнота измерений группы попыток.
type Completeness string

const (
	// CompletenessComplete — расход всех вызовов полностью подтверждён.
	CompletenessComplete Completeness = "complete"
	// CompletenessPartial — есть известные значения и пробелы.
	CompletenessPartial Completeness = "partial"
	// CompletenessUnknown — данных о расходе обнаруженных вызовов нет вовсе.
	CompletenessUnknown Completeness = "unknown"
)

// UsageProjection — проекция журнала попыток на числа: обращения, пропуски и
// независимые счётчики входа (обычный, кэш-чтение, кэш-запись) и выхода.
type Presence struct{ Input, Output, Read, Creation bool }

type UsageProjection struct {
	Limitations              map[Gap]int
	Known                    Presence
	Tools                    int
	Missing                  map[Gap]int
	Partial                  map[Gap]int
	Calls                    int // подтверждённых отправок (отмена до отправки их не создаёт)
	UncertainSends           int // отправки, не подтверждённые из-за сбоя транспорта
	CallsWithoutUsage        int // обращений, совсем не давших usage
	Completeness             Completeness
	Gaps                     map[Gap]int // пропуски по причинам
	TotalInputTokens         int         // общий вход вместе с кэшем
	OrdinaryInputTokens      int         // вход без кэша
	CacheReadInputTokens     int
	CacheCreationInputTokens int
	OutputTokens             int
	CountersExact            bool // независимая точность счётчиков: источник не скрытен
}

// UsageGroup — проекция журнала по непосредственному агенту, роли, модели и
// полосе: суммы одной группы; родительские итоги выводятся из частей.
type UsageGroup struct {
	Owner, Role, Model string
	Band               Band
	UsageProjection
}

type UsageSink interface {
	Plan(owner, role, model string, band Band) Attempt
	ConfirmSent(a Attempt)
	Retry(a Attempt) Attempt
	Cancel(a Attempt)
	MarkSendUncertain(a Attempt)
	Observe(a Attempt, o Observation)
	NoteGap(a Attempt, g Gap)
	Finish(a Attempt)
}

// AttemptState — состояние попытки в журнале: planned — намерение без
// отправки; sent — отправлена; uncertain — отправка не подтверждена;
// cancelled — отменена до отправки;
// interrupted — закрыта восстановлением; done — завершена штатно.
type AttemptState string

const AttemptLegacy AttemptState = "legacy"

const (
	AttemptPlanned     AttemptState = "planned"
	AttemptSent        AttemptState = "sent"
	AttemptUncertain   AttemptState = "uncertain"
	AttemptCancelled   AttemptState = "cancelled"
	AttemptInterrupted AttemptState = "interrupted"
	AttemptDone        AttemptState = "done"
)

// Attempt — намерение отправки: фиксируется до транспорта и хранит уникальные
// ID, владельца, роль, модель и полосу. Повтор получает новый ID.
type Attempt struct {
	ID    string
	Owner string
	Role  string
	Model string
	Band  Band
}

type Record struct {
	Attempt      Attempt
	State        AttemptState
	Observations []Observation
	Gaps         []Gap
}

type AttemptLedger struct {
	mu      sync.Mutex
	order   []string
	entries map[string]Record
}

func NewAttemptLedger() *AttemptLedger { return &AttemptLedger{entries: map[string]Record{}} }
func (l *AttemptLedger) Restore(r Record) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.entries[r.Attempt.ID]; !ok {
		l.order = append(l.order, r.Attempt.ID)
	}
	l.entries[r.Attempt.ID] = r
}
func (l *AttemptLedger) Plan(owner, role, model string, b Band) Attempt {
	a := Attempt{rand.Text(), owner, role, model, b}
	l.Restore(Record{Attempt: a, State: AttemptPlanned})
	return a
}
func (l *AttemptLedger) update(a Attempt, fn func(*Record)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r, ok := l.entries[a.ID]; ok {
		fn(&r)
		l.entries[a.ID] = r
	}
}
func (l *AttemptLedger) transition(a Attempt, from, to AttemptState) {
	l.update(a, func(r *Record) {
		if r.State == from {
			r.State = to
		}
	})
}
func (l *AttemptLedger) ConfirmSent(a Attempt) { l.transition(a, AttemptPlanned, AttemptSent) }
func (l *AttemptLedger) Cancel(a Attempt)      { l.transition(a, AttemptPlanned, AttemptCancelled) }
func (l *AttemptLedger) MarkSendUncertain(a Attempt) {
	l.transition(a, AttemptPlanned, AttemptUncertain)
	l.transition(a, AttemptSent, AttemptUncertain)
}
func (l *AttemptLedger) Finish(a Attempt) { l.transition(a, AttemptSent, AttemptDone) }
func (l *AttemptLedger) Retry(a Attempt) Attempt {
	l.Finish(a)
	return l.Plan(a.Owner, a.Role, a.Model, a.Band)
}
func (l *AttemptLedger) Observe(a Attempt, o Observation) {
	l.update(a, func(r *Record) {
		for _, old := range r.Observations {
			if o.EventID != "" && old.EventID == o.EventID && (o.Semantics != UsageSnapshot || old.Version == o.Version) {
				return
			}
		}
		r.Observations = append(r.Observations, o)
	})
}
func (l *AttemptLedger) NoteGap(a Attempt, g Gap) {
	l.update(a, func(r *Record) {
		if !slices.Contains(r.Gaps, g) {
			r.Gaps = append(r.Gaps, g)
		}
	})
}
func (l *AttemptLedger) record(a Attempt) (Record, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.entries[a.ID]
	return r, ok
}
func (l *AttemptLedger) Records() []Record {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Record, 0, len(l.order))
	for _, id := range l.order {
		out = append(out, l.entries[id])
	}
	return out
}
func (l *AttemptLedger) Project() UsageProjection { p, _ := ProjectRecords(l.Records()); return p }
func (l *AttemptLedger) Groups() []UsageGroup     { _, g := ProjectRecords(l.Records()); return g }

func newProjection() UsageProjection {
	return UsageProjection{Limitations: map[Gap]int{}, Completeness: CompletenessComplete, CountersExact: true, Gaps: map[Gap]int{}, Missing: map[Gap]int{}, Partial: map[Gap]int{}}
}

// ProjectRecords строит обе проекции по одному снимку журнала.
func ProjectRecords(records []Record) (UsageProjection, []UsageGroup) {
	total := newProjection()
	var groups []UsageGroup
	index := map[Attempt]int{}
	for _, r := range records {
		if r.State == AttemptPlanned || r.State == AttemptCancelled {
			continue
		}
		k := r.Attempt
		k.ID = ""
		i, ok := index[k]
		if !ok {
			i = len(groups)
			index[k] = i
			groups = append(groups, UsageGroup{k.Owner, k.Role, k.Model, k.Band, newProjection()})
		}
		total.add(r)
		groups[i].add(r)
	}
	return total, groups
}

func (p *UsageProjection) add(r Record) {
	if r.State == "tool" {
		p.Tools++
		return
	}
	var reason Gap
	if len(r.Gaps) > 0 {
		reason = r.Gaps[0]
	}
	overlap := false
	if r.State == AttemptUncertain {
		p.UncertainSends++
		p.Limitations["uncertain_send"]++
		p.CountersExact = false
		if reason == "" {
			reason = "uncertain_send"
		}
	} else {
		// Ответы CLI с разными ID независимы. Итог процесса покрывает их.
		replies := map[string]UsageFields{}
		for _, o := range r.Observations {
			if o.Reply == "" {
				continue
			}
			prev := replies[o.Reply]
			u := o.Usage
			if u.InputTokens != nil {
				prev.InputTokens = u.InputTokens
			}
			if u.OutputTokens != nil {
				prev.OutputTokens = u.OutputTokens
			}
			if u.CacheReadInputTokens != nil {
				prev.CacheReadInputTokens = u.CacheReadInputTokens
			}
			if u.CacheCreationInputTokens != nil {
				prev.CacheCreationInputTokens = u.CacheCreationInputTokens
			}
			replies[o.Reply] = prev
		}
		if r.State != AttemptLegacy {
			p.Calls += max(1, len(replies))
		} else {
			reason = "legacy"
		}
		// Снимок заменяет только названные поля. Повторы отсекаются при записи.
		var values, versions [4]int
		var seen [4]bool
		emptyReplies := 0
		for _, u := range replies {
			if !(Observation{Usage: u}).HasAny() {
				emptyReplies++
			}
			for i, v := range []*int{u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens} {
				if v != nil {
					values[i] += *v
					seen[i] = true
				}
			}
			if u.InputTokens == nil || u.OutputTokens == nil {
				if reason == "" {
					reason = "missing_fields"
				}
			}
		}
		if r.State == AttemptLegacy {
			p.CountersExact = false
			p.Limitations["legacy"]++
		} else if slices.ContainsFunc(r.Observations, func(o Observation) bool { return o.Inexact }) {
			p.CountersExact = false
			p.Limitations[GapOpaqueCLI]++
		}
		for _, o := range r.Observations {
			if o.Reply != "" {
				continue
			}
			u := o.Usage
			for i, v := range []*int{u.InputTokens, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens} {
				if v == nil || o.Version < versions[i] {
					continue
				}
				if o.Summary && *v < values[i] {
					// Расхождение итога с ответами — добавочная причина, не замена исходной.
					overlap = true
					continue
				}
				if o.Semantics == UsageSnapshot {
					values[i] = 0
					versions[i] = o.Version
				}
				values[i] += *v
				seen[i] = true
			}
		}
		p.TotalInputTokens += values[0]
		p.OutputTokens += values[1]
		p.CacheReadInputTokens += values[2]
		p.CacheCreationInputTokens += values[3]
		p.OrdinaryInputTokens += max(0, values[0]-values[2]-values[3])
		p.Known.Input = p.Known.Input || seen[0]
		p.Known.Output = p.Known.Output || seen[1]
		p.Known.Read = p.Known.Read || seen[2]
		p.Known.Creation = p.Known.Creation || seen[3]
		if (!seen[0] || !seen[1]) && reason == "" {
			reason = "missing_fields"
		}
		if emptyReplies > 0 && slices.Contains(seen[:], true) {
			p.CallsWithoutUsage += emptyReplies
			p.Missing["no_usage"] += emptyReplies
		}
		if !slices.Contains(seen[:], true) {
			if r.State != AttemptLegacy {
				p.CallsWithoutUsage += max(1, len(replies))
			}
			if reason == "missing_fields" {
				reason = "no_usage"
			}
			if r.State != AttemptLegacy {
				for _, g := range attemptReasons(reason, r.Gaps, overlap) {
					p.Missing[g] += max(1, len(replies))
				}
			}
		} else {
			for _, g := range attemptReasons(reason, r.Gaps, overlap) {
				p.Partial[g]++
			}
		}
	}
	for _, g := range attemptReasons(reason, r.Gaps, overlap) {
		p.Gaps[g]++
	}
	if p.Known == (Presence{}) {
		p.Completeness = CompletenessUnknown
	} else if len(p.Gaps) > 0 {
		p.Completeness = CompletenessPartial
	}
}

// RecordTool фиксирует передачу обработчику независимо от обращений к модели.
func RecordTool(s UsageSink, owner, role, model string, band Band) {
	if t, ok := s.(interface{ Tool(Attempt) }); ok {
		t.Tool(Attempt{rand.Text(), owner, role, model, band})
	}
}
func (l *AttemptLedger) Tool(a Attempt) { l.Restore(Record{Attempt: a, State: "tool"}) }
func (d *DurableLedger) Tool(a Attempt) { d.AttemptLedger.Tool(a); d.persist(a) }

type AttemptStore interface {
	Save(r Record) error
	Load() ([]Record, error)
}

// DurableLedger — журнал попыток с устойчивым хранилищем: каждое изменение
// состояния попытки пишется в журнал до возврата вызывающему (до публикации
// прогресса); ошибки записи сообщаются явно через OnError и запоминаются.
// Зависимости внедряются вручную. Потокобезопасен.
type DurableLedger struct {
	*AttemptLedger
	store    AttemptStore
	onErr    func(error)
	writeErr error
	OnSaved  func(Record)
	writes   sync.Mutex
	mu       sync.Mutex
}

// NewDurableLedger создаёт журнал с устойчивым хранилищем; store nil —
// журнал работает в памяти. OnError сообщает об ошибках записи явно.
func NewDurableLedger(store AttemptStore, onError func(error)) *DurableLedger {
	return &DurableLedger{AttemptLedger: NewAttemptLedger(), store: store, onErr: onError}
}

// WriteError — последняя ошибка записи журнала (явное сообщение о сбое).
func (d *DurableLedger) WriteError() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.writeErr
}

func (d *DurableLedger) fail(err error) {
	d.mu.Lock()
	d.writeErr = err
	d.mu.Unlock()
	if d.onErr != nil {
		d.onErr(err)
	}
}

func (d *DurableLedger) persist(a Attempt) {
	if d.store == nil {
		return
	}
	d.writes.Lock()
	defer d.writes.Unlock()
	r, ok := d.record(a)
	if !ok {
		return
	}
	if err := d.store.Save(r); err != nil {
		d.fail(fmt.Errorf("record attempt %s: %w", a.ID, err))
		return
	}
	if d.OnSaved != nil {
		d.OnSaved(r)
	}
}

// Plan фиксирует намерение и пишет его в журнал до публикации.
func (d *DurableLedger) Plan(owner, role, model string, band Band) Attempt {
	a := d.AttemptLedger.Plan(owner, role, model, band)
	d.persist(a)
	return a
}

// ConfirmSent подтверждает отправку и пишет состояние до публикации.
func (d *DurableLedger) ConfirmSent(a Attempt) {
	d.AttemptLedger.ConfirmSent(a)
	d.persist(a)
}

// Retry создаёт повтор с новым ID; исходная попытка и повтор пишутся в журнал.
func (d *DurableLedger) Retry(a Attempt) Attempt {
	r := d.AttemptLedger.Retry(a)
	d.persist(a)
	d.persist(r)
	return r
}

// Cancel отменяет намерение до отправки и пишет состояние.
func (d *DurableLedger) Cancel(a Attempt) {
	d.AttemptLedger.Cancel(a)
	d.persist(a)
}

// MarkSendUncertain отмечает неопределённую отправку и пишет состояние.
func (d *DurableLedger) MarkSendUncertain(a Attempt) {
	d.AttemptLedger.MarkSendUncertain(a)
	d.persist(a)
}

// Observe сохраняет наблюдение и пишет состояние попытки до публикации.
func (d *DurableLedger) Observe(a Attempt, o Observation) {
	d.AttemptLedger.Observe(a, o)
	d.persist(a)
}

// NoteGap фиксирует причину и пишет состояние до публикации.
func (d *DurableLedger) NoteGap(a Attempt, g Gap) {
	d.AttemptLedger.NoteGap(a, g)
	d.persist(a)
}

// Finish закрывает попытку штатно; завершение пишется в журнал.
func (d *DurableLedger) Finish(a Attempt) {
	d.AttemptLedger.Finish(a)
	d.persist(a)
}

// Recover читает журнал и закрывает осиротевшие попытки причиной interruption:
// восстановление идемпотентно — повторное открытие не дублирует частей и
// пропусков. Ошибки чтения и записи сообщаются явно.
func (d *DurableLedger) Recover() {
	if d.store == nil {
		return
	}
	recs, err := d.store.Load()
	if err != nil {
		d.fail(fmt.Errorf("load attempt journal: %w", err))
		return
	}
	for _, r := range recs {
		d.Restore(r)
	}
	for _, r := range recs {
		switch r.State {
		case AttemptPlanned:
			d.MarkSendUncertain(r.Attempt)
		case AttemptSent:
			r.State = AttemptInterrupted
			if len(r.Gaps) == 0 {
				r.Gaps = []Gap{GapInterrupted}
			}
			d.Restore(r)
			d.persist(r.Attempt)
		}
	}
}

// Breakdown группирует расход по независимым осям.
func Breakdown(records []Record) (map[string]UsageProjection, map[Band]UsageProjection) {
	models := map[string]UsageProjection{}
	bands := map[Band]UsageProjection{}
	for _, r := range records {
		if r.State == AttemptPlanned || r.State == AttemptCancelled {
			continue
		}
		m, b := r.Attempt.Model, r.Attempt.Band
		x, ok := models[m]
		if !ok {
			x = newProjection()
		}
		x.add(r)
		models[m] = x
		y, ok := bands[b]
		if !ok {
			y = newProjection()
		}
		y.add(r)
		bands[b] = y
	}
	return models, bands
}

// attemptReasons — все причины неполноты попытки без повторов: основная,
// записанные адаптером и расхождение сводного итога.
func attemptReasons(primary Gap, gaps []Gap, overlap bool) []Gap {
	var out []Gap
	add := func(g Gap) {
		if g != "" && !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	add(primary)
	for _, g := range gaps {
		add(g)
	}
	if overlap {
		add("overlap")
	}
	return out
}

// AttemptModel — ключ модели в учёте: имя профиля, как в истории чата;
// без имени — id модели. Один ключ у оркестратора, explorer и ролей роя.
func AttemptModel(p config.Profile) string {
	if p.Name != "" {
		return p.Name
	}
	return p.Model
}
