package run

import (
	"errors"
	"fmt"
	"github.com/openfibe/openfibe/internal/core/scheduler"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/selector"
	"github.com/openfibe/openfibe/internal/core/swarm"
	"github.com/openfibe/openfibe/internal/core/timing"
)

// EventKind — вид события прогресса прогона.
type EventKind string

const (
	EventStageStart     EventKind = "stage_start"
	EventCandidateStart EventKind = "candidate_start"
	// EventCandidateGate — гейт кандидата роя начался или, при Waiting, ждёт очереди
	// команд проекта (serial-commands).
	EventCandidateGate EventKind = "candidate_gate"
	EventCandidateDone EventKind = "candidate_done"
	EventTaskDone      EventKind = "task_done"
	// EventAgentProgress — ход агента прогона: ответ модели или начало
	// инструмента (add-gui, spec cli-run «Событие хода агента прогона»).
	EventAgentProgress EventKind = "agent_progress"
	// EventPaidCall — начат платный вызов; PaidCalls — итог задачи вместе с
	// планировщиком (add-gui 5.6: карточка прогона показывает его по ходу).
	EventPaidCall EventKind = "paid_call"
	// EventStageUsage — токены агента шага Stage (сумма попыток) после его ответа;
	// без токенов события нет (agent-models).
	EventStageUsage EventKind = "stage_usage"
	// EventReviewStart — ревьюер-советник Reviewer ждёт допуска или работает: по
	// одному на каждого сразу после начала шага review.
	EventReviewStart EventKind = "review_start"
	// EventReviewDone — готова запись ревьюера-советника, в том числе пропущенного
	// (advisory-reviewers, design §5).
	EventReviewDone EventKind = "review_done"
	// EventRunUsage — счёт вызовов и токенов прогона по полосам после каждого
	// изменения (cli-run «Счёт прогона в событиях и отчёте»); терминал не печатает.
	EventRunUsage EventKind = "run_usage"
)

// AgentRole — роль агента прогона в событии agent_progress.
type AgentRole string

const (
	RoleTestAuthor AgentRole = "test_author"
	RoleCandidate  AgentRole = "candidate"
	RoleRepair     AgentRole = "repair"
	RoleEscalate   AgentRole = "escalate"
	// RoleReviewer — ревьюер-советник; Index — его номер в списке режима, с 1.
	RoleReviewer AgentRole = "reviewer"
)

// Stage — шаг прогона, о начале которого сообщает stage_start.
type Stage string

const (
	// StagePlan — построение плана планировщиком (fibe plan / fibe do).
	StagePlan       Stage = "plan"
	StagePreflight  Stage = "preflight"
	StageTestAuthor Stage = "test_author"
	StageSwarm      Stage = "swarm"
	StageRecheck    Stage = "recheck"
	StageProbes     Stage = "probes"
	StageJudge      Stage = "judge"
	StageRepair     Stage = "repair"
	StageEscalate   Stage = "escalate"
	StageBranch     Stage = "branch"
	// StageReview — ревьюеры-советники читают патч победителя (advisory-reviewers).
	StageReview Stage = "review"
)

// Spend — счёт одной полосы прогона: вызовы, токены входа (вместе с кэшем) и выхода.
// Разбивка входа (complete-token-accounting): 0 означает, что поле не передавалось;
// старые отчёты читаются без них и не переписываются.
type Spend struct {
	Calls                    int `json:"calls"`
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens,omitempty"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens,omitempty"`
	OrdinaryInputTokens      int `json:"ordinary_input_tokens,omitempty"`
}

// Usage — счёт вызовов и токенов прогона по платной и бесплатной полосе.
// Структура сравнима и не расширяется: детали учёта (complete-token-accounting)
// несут UsageDetail в событии и отчёте.
type Usage struct {
	Paid Spend `json:"paid"`
	Free Spend `json:"free"`
}

// UsageDetail — детализация расхода прогона (complete-token-accounting,
// tasks 2.1): записи попыток по агентам, моделям и полосам, разбивка входа,
// пропуски, полнота и точность; поля необязательны — старые отчёты и события
// читаются без них и не переписываются. Строится из того же журнала попыток,
// что счёт полос: единый источник событий, отчёта и сеанса.
type UsageDetail struct {
	Records           []executor.Record                          `json:"records,omitempty"`
	Total             executor.UsageProjection                   `json:"total"`
	Models            map[string]executor.UsageProjection        `json:"models,omitempty"`
	Bands             map[executor.Band]executor.UsageProjection `json:"bands,omitempty"`
	Version           uint64                                     `json:"version"`
	Groups            []executor.UsageGroup                      `json:"groups,omitempty"`
	Gaps              map[string]int                             `json:"gaps,omitempty"`
	Completeness      string                                     `json:"completeness,omitempty"`
	CallsWithoutUsage int                                        `json:"calls_without_usage,omitempty"`
	UncertainSends    int                                        `json:"uncertain_sends,omitempty"`
	CountersExact     bool                                       `json:"counters_exact"`
	// Unallocated — нераспределённый остаток платной полосы: суммы, не покрытые
	// записями попыток (старые агрегаты без разбивки); UnallocatedFree — то же
	// для бесплатной. Нераспределённые суммы выделяются отдельно.
	Unallocated     Spend  `json:"unallocated,omitempty"`
	UnallocatedFree *Spend `json:"unallocated_free,omitempty"`
}

func (d *UsageDetail) empty() bool {
	return d == nil || (len(d.Groups) == 0 && len(d.Gaps) == 0 && d.Completeness == "" &&
		d.CallsWithoutUsage == 0 && d.UncertainSends == 0 && d.UnallocatedFree == nil &&
		d.Unallocated == (Spend{}))
}

// Event — типизированное событие прогресса прогона задачи.
// Time и TaskID проставляет внутренний эмиттер; остальные поля заполняются по виду события.
type Event struct {
	Generation              *scheduler.Sample `json:",omitempty"`
	Timing                  *timing.Summary   `json:",omitempty"`
	Fix, Fallback, Accepted bool
	Time                    time.Time
	TaskID                  string
	Kind                    EventKind
	Stage                   Stage                  // для stage_start и stage_usage
	Index                   int                    // для candidate_*
	Lens                    swarm.Lens             // для candidate_*
	Candidate               *swarm.CandidateResult // для candidate_done
	Waiting                 bool                   // для candidate_gate: гейт ещё ждёт очереди
	Status                  Status                 // для task_done
	Reason                  string                 // для task_done: причина JUDGE_UNAVAILABLE / ошибки
	// Role и Progress — для agent_progress; Index — номер кандидата
	// (у test_author — номер попытки). Содержимого файлов и вывода команд нет.
	Role     AgentRole
	Progress *executor.AgentProgress
	// Model и Paid — модель и платность агента: для stage_start шага одного агента,
	// candidate_start и review_start. Профиль без модели называется своим именем.
	Model string
	Paid  bool
	// InputTokens, OutputTokens — для stage_usage.
	InputTokens  int
	OutputTokens int
	// PaidCalls — для paid_call: платных вызовов задачи к этому моменту.
	PaidCalls int
	// Usage — для run_usage: снимок счёта задачи (платная полоса вместе с планировщиком).
	Usage Usage
	// UsageDetail — для run_usage: детализация учёта попыток (complete-token-accounting).
	UsageDetail *UsageDetail
	// Reviewer — профиль ревьюера для review_start; Index — его номер, с 1.
	Reviewer string
	// Review — для review_done; Index — тот же номер.
	Review *review.Review
}

// emitter — последовательный эмиттер событий: мьютекс гарантирует, что вызовы
// колбэка OnEvent не пересекаются во времени; nil-колбэк — no-op. Под тем же
// мьютексом живёт счёт прогона: изменение счёта и отправка run_usage — один захват,
// иначе параллельные кандидаты прислали бы итоги не по порядку.
type emitter struct {
	previousGeneration []scheduler.Sample
	session            *scheduler.Session
	timing             *timing.Recorder
	mu                 sync.Mutex
	fn                 func(Event)
	taskID             string
	paid               int                     // платные вызовы задачи, вместе с потраченными до этого эмиттера
	usageByLane        Usage                   // счёт вызовов и токенов по полосам
	track              bool                    // счёт ведётся; выключается для отчёта без счёта (fibe select)
	ledger             *executor.AttemptLedger // журнал попыток прогона (complete-token-accounting)
	durable            *executor.DurableLedger // устойчивый журнал попыток; nil — только память
	usageErrors        []string                // явные ошибки записи журнала попыток
	version            uint64
}

func newEmitter(fn func(Event), taskID string) *emitter {
	return &emitter{fn: fn, taskID: taskID, track: true, ledger: executor.NewAttemptLedger()}
}

// withDurableJournal подключает устойчивый журнал попыток прогона и
// восстановление осиротевших попыток (complete-token-accounting, tasks 1.5).
func (em *emitter) withDurableJournal(store executor.AttemptStore, onError func(error)) *emitter {
	d := executor.NewDurableLedger(store, onError)
	d.Recover()
	for _, r := range d.Records() {
		em.ledger.Restore(r)
	}
	d.OnSaved = func(r executor.Record) {
		em.mu.Lock()
		defer em.mu.Unlock()
		em.ledger.Restore(r)
		if r.State != executor.AttemptPlanned && r.State != executor.AttemptCancelled {
			em.emitUsageLocked()
		}
	}
	em.durable = d
	return em
}

// usageSink — приёмник наблюдений для запросов исполнителей: устойчивый
// журнал, если подключён.
func (em *emitter) usageSink() executor.UsageSink {
	if em.durable != nil {
		return em.durable
	}
	return em.ledger
}

// freshJournal — журнал новой задачи: прежний usage.db того же TaskID —
// расход прошлой попытки, в счёт новой он не входит.
func (em *emitter) freshJournal(dir string) {
	base := filepath.Join(dir, "usage.db")
	for _, p := range []string{base, base + "-wal", base + "-shm", base + "-journal"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			em.mu.Lock()
			em.usageErrors = append(em.usageErrors, fmt.Sprintf("reset usage journal: %v", err))
			em.mu.Unlock()
		}
	}
	em.journal(dir)
}

func (em *emitter) journal(dir string) {
	em.withDurableJournal(executor.NewAttemptJournal(filepath.Join(dir, "usage.db")), func(err error) {
		em.mu.Lock()
		defer em.mu.Unlock()
		if len(em.usageErrors) == 0 {
			em.usageErrors = append(em.usageErrors, err.Error())
		}
	})
}

func (em *emitter) emit(ev Event) {
	if em == nil {
		return
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	em.emitLocked(ev)
}

// emitLocked отправляет событие под уже захваченным мьютексом; nil-колбэк — no-op.
func (em *emitter) emitLocked(ev Event) {
	if em == nil || em.fn == nil {
		return
	}
	ev.Time = time.Now()
	ev.TaskID = em.taskID
	em.fn(ev)
}

// seedPaid задаёт вызовы, потраченные до эмиттера: планировщиком fibe do или прогоном до fibe select.
func (em *emitter) seedPaid(n int) {
	em.mu.Lock()
	em.paid = n
	em.mu.Unlock()
}

// seedUsage задаёт счёт, начатый до эмиттера (планировщик fibe do, fibe select):
// записи попыток и агрегаты прежнего отчёта не переписываются, а вкладываются
// в снимок как неперекрывающийся остаток (приоритет: записи попыток, затем остаток).
func (em *emitter) seedUsage(u Usage) {
	em.mu.Lock()
	em.usageByLane = u
	em.mu.Unlock()
}

// seedUsageDetail задаёт неперекрывающийся остаток деталей прежнего отчёта.
func (em *emitter) seedUsageDetail(d UsageDetail) {
	em.mu.Lock()
	em.version = d.Version
	for _, r := range d.Records {
		em.ledger.Restore(r)
	}
	em.mu.Unlock()
}

// disableUsage выключает счёт: отчёт без счёта не продолжает и не начинает его
// (cli-run «Повтор судьи по старому отчёту»).
func (em *emitter) disableUsage() {
	em.mu.Lock()
	em.track = false
	em.mu.Unlock()
}

// snapshotUsage — снимок текущего счёта с деталями попыток.
func (em *emitter) snapshotUsage() (Usage, *UsageDetail) {
	em.mu.Lock()
	defer em.mu.Unlock()
	d := em.usageDetailLocked()
	if d.empty() {
		d = nil
	}
	return em.lanesLocked(d), d
}

// stamp пишет в отчёт снимок счёта перед записью (design §2); у выключенного
// счёта поле не появляется. Снимок — единый источник для событий, отчёта и
// сеанса: полосы, записи попыток и метаданные полноты.
func (em *emitter) stamp(rep *RunReport) {
	if em == nil {
		return
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	if len(em.usageErrors) > 0 {
		rep.UsageError = strings.Join(em.usageErrors, "; ")
	}
	if !em.track {
		return
	}
	d := em.usageDetailLocked()
	u := em.lanesLocked(d)
	rep.Usage = &u
	if !d.empty() {
		rep.UsageDetail = d
	}
}

// usageDetailLocked — детализация учёта попыток под уже захваченным мьютексом.
func (em *emitter) usageDetailLocked() *UsageDetail {
	records := em.ledger.Records()
	if len(records) == 0 {
		return nil
	}
	p, groups := executor.ProjectRecords(records)
	models, bands := executor.Breakdown(records)
	d := &UsageDetail{
		Version: em.version, Records: records, Total: p, Models: models, Bands: bands,
		Groups: groups, Gaps: map[string]int{}, Completeness: string(p.Completeness),
		CallsWithoutUsage: p.CallsWithoutUsage, UncertainSends: p.UncertainSends, CountersExact: p.CountersExact,
	}
	for g, n := range p.Gaps {
		d.Gaps[string(g)] = n
	}
	d.Unallocated = unallocatedRemainder(em.usageByLane.Paid, paidGroups(groups))
	free := unallocatedRemainder(em.usageByLane.Free, freeGroups(groups))
	if free != (Spend{}) {
		d.UnallocatedFree = &free
	}
	return d
}

func paidGroups(groups []executor.UsageGroup) []executor.UsageGroup {
	var out []executor.UsageGroup
	for _, g := range groups {
		if g.Band == executor.BandPaid {
			out = append(out, g)
		}
	}
	return out
}

func freeGroups(groups []executor.UsageGroup) []executor.UsageGroup {
	var out []executor.UsageGroup
	for _, g := range groups {
		if g.Band != executor.BandPaid {
			out = append(out, g)
		}
	}
	return out
}

// unallocatedRemainder — разность полосы и суммы её групп (неотрицательная).
func unallocatedRemainder(lane Spend, groups []executor.UsageGroup) Spend {
	var sum Spend
	for _, g := range groups {
		sum.Calls += g.Calls
		sum.InputTokens += g.TotalInputTokens
		sum.OutputTokens += g.OutputTokens
		sum.CacheReadInputTokens += g.CacheReadInputTokens
		sum.CacheCreationInputTokens += g.CacheCreationInputTokens
		sum.OrdinaryInputTokens += g.OrdinaryInputTokens
	}
	diff := func(a, b int) int {
		if a-b > 0 {
			return a - b
		}
		return 0
	}
	return Spend{
		Calls: diff(lane.Calls, sum.Calls), InputTokens: diff(lane.InputTokens, sum.InputTokens),
		OutputTokens:             diff(lane.OutputTokens, sum.OutputTokens),
		CacheReadInputTokens:     diff(lane.CacheReadInputTokens, sum.CacheReadInputTokens),
		CacheCreationInputTokens: diff(lane.CacheCreationInputTokens, sum.CacheCreationInputTokens),
		OrdinaryInputTokens:      diff(lane.OrdinaryInputTokens, sum.OrdinaryInputTokens),
	}
}

// Сохраняем прежний счёт запусков. Промежуточные данные и повторы могут
// опережать итог исполнителя или не попасть в него после ошибки.
func (em *emitter) lanesLocked(d *UsageDetail) Usage {
	u := em.usageByLane
	if d == nil {
		return u
	}
	for b, lane := range map[executor.Band]*Spend{executor.BandPaid: &u.Paid, executor.BandFree: &u.Free} {
		p := d.Bands[b]
		lane.InputTokens = max(lane.InputTokens, p.TotalInputTokens)
		lane.OutputTokens = max(lane.OutputTokens, p.OutputTokens)
		lane.CacheReadInputTokens = p.CacheReadInputTokens
		lane.CacheCreationInputTokens = p.CacheCreationInputTokens
		lane.OrdinaryInputTokens = p.OrdinaryInputTokens
	}
	return u
}

// emitUsageLocked шлёт run_usage копией счёта под уже захваченным мьютексом.
func (em *emitter) emitUsageLocked() {
	if !em.track {
		return
	}
	em.version++
	d := em.usageDetailLocked()
	ev := Event{Kind: EventRunUsage, Usage: em.lanesLocked(d), UsageDetail: d}
	em.emitLocked(ev)
}

// spend учитывает начатый платный вызов в счётчике n (отчёта или планировщика)
// и отмечает его событиями: paid_call с итогом задачи и run_usage. Один захват
// меняет и счётчик отчёта, и Usage.Paid.Calls, поэтому они не расходятся.
func (em *emitter) spend(n *int) {
	*n++
	em.mu.Lock()
	defer em.mu.Unlock()
	em.paid++
	if em.track {
		em.usageByLane.Paid.Calls++
	}
	em.emitLocked(Event{Kind: EventPaidCall, PaidCalls: em.paid})
	em.emitUsageLocked()
}

// startFreeCall учитывает начатый бесплатный вызов: автор тестов, repair(1),
// кандидат бесплатной полосы, критик-консультант, допущенный ревьюер.
func (em *emitter) startFreeCall() {
	if em == nil {
		return
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	if !em.track {
		return
	}
	em.usageByLane.Free.Calls++
	em.emitUsageLocked()
}

// addTokens учитывает токены вернувшегося агента полосы paid; без токенов
// события нет (как у stage_usage). Счёт меняется и при nil-колбэке.
func (em *emitter) addTokens(paid bool, in, out int) {
	if em == nil || (in <= 0 && out <= 0) {
		return
	}
	em.mu.Lock()
	defer em.mu.Unlock()
	if !em.track {
		return
	}
	s := &em.usageByLane.Free
	if paid {
		s = &em.usageByLane.Paid
	}
	s.InputTokens += in
	s.OutputTokens += out
	em.emitUsageLocked()
}

func (em *emitter) start(stage Stage) {
	em.emit(Event{Kind: EventStageStart, Stage: stage})
}

// startAgent — начало шага, который ведёт один агент профиля prof.
func (em *emitter) startAgent(stage Stage, prof config.Profile) {
	em.emit(Event{Kind: EventStageStart, Stage: stage, Model: modelOf(prof), Paid: prof.Lane == config.LanePaid})
}

// usage сообщает токены агента шага; исполнитель их не вернул — события нет.
func (em *emitter) usage(stage Stage, in, out int) {
	if in > 0 || out > 0 {
		em.emit(Event{Kind: EventStageUsage, Stage: stage, InputTokens: in, OutputTokens: out})
	}
}

// judgeUsage — токены судьи в событии шага; при отказе вердикта нет и события нет.
// В счёт прогона токены судьи входят через execTokens, в том числе при отказе.
func (em *emitter) judgeUsage(v *selector.JudgeVerdict) {
	if v != nil {
		em.usage(StageJudge, v.ExecResult.InputTokens, v.ExecResult.OutputTokens)
	}
}

// execTokens — обработчик ответа платного агента: токены входят в счёт,
// даже если агент отказал и вердикта или матрицы нет; обращения фиксирует
// приёмник попыток, внедрённый в запрос исполнителя.
func (em *emitter) execTokens() func(executor.ExecResult) {
	return func(r executor.ExecResult) { em.addTokens(true, r.InputTokens, r.OutputTokens) }
}

// candTokens — ответ исполнителя кандидата, дожима или эскалации: токены входят в счёт
// по полосе профиля, чем бы дальше ни кончились дифф и гейт.
func (em *emitter) candTokens(prof config.Profile, r executor.ExecResult) {
	em.addTokens(prof.Lane == config.LanePaid, r.InputTokens, r.OutputTokens)
}

// modelOf — модель профиля; у профиля без модели — его имя.
func modelOf(prof config.Profile) string {
	if prof.Model != "" {
		return prof.Model
	}
	return prof.Name
}

func (em *emitter) candStart(index int, lens swarm.Lens, prof config.Profile) {
	em.emit(Event{Kind: EventCandidateStart, Index: index, Lens: lens, Model: modelOf(prof), Paid: prof.Lane == config.LanePaid})
	// Платный кандидат роя (--quality) учтён spend'ом при запуске ExtraPaidProfile;
	// бесплатный — здесь, ровно один раз на запуск.
	if prof.Lane != config.LanePaid {
		em.startFreeCall()
	}
}

func (em *emitter) candGate(index int, lens swarm.Lens, waiting bool) {
	em.emit(Event{Kind: EventCandidateGate, Index: index, Lens: lens, Waiting: waiting})
}

func (em *emitter) candDone(c swarm.CandidateResult) {
	em.emit(Event{Kind: EventCandidateDone, Index: c.Index, Lens: c.Lens, Candidate: &c})
}

func (em *emitter) taskDone(status Status, reason string) {
	em.emit(Event{Kind: EventTaskDone, Status: status, Reason: reason})
}

// progress возвращает обработчик хода агента роли role: для роя — по номеру
// и ракурсу кандидата; nil — событий никто не ждёт.
func (em *emitter) progress(role AgentRole) func(index int, lens swarm.Lens, p executor.AgentProgress) {
	if em == nil || em.fn == nil {
		return nil
	}
	return func(index int, lens swarm.Lens, p executor.AgentProgress) {
		em.emit(Event{Kind: EventAgentProgress, Role: role, Index: index, Lens: lens, Progress: &p})
	}
}
