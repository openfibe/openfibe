package run

import (
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/swarm"
)

// EventKind — вид события прогресса прогона.
type EventKind string

const (
	EventStageStart     EventKind = "stage_start"
	EventCandidateStart EventKind = "candidate_start"
	EventCandidateDone  EventKind = "candidate_done"
	EventTaskDone       EventKind = "task_done"
	// EventAgentProgress — ход агента прогона: ответ модели или начало
	// инструмента (add-gui, spec cli-run «Событие хода агента прогона»).
	EventAgentProgress EventKind = "agent_progress"
	// EventPaidCall — начат платный вызов; PaidCalls — итог задачи вместе с
	// планировщиком (add-gui 5.6: карточка прогона показывает его по ходу).
	EventPaidCall EventKind = "paid_call"
	// EventReviewStart — ревьюер-советник Reviewer ждёт допуска или работает: по
	// одному на каждого сразу после начала шага review.
	EventReviewStart EventKind = "review_start"
	// EventReviewDone — готова запись ревьюера-советника, в том числе пропущенного
	// (advisory-reviewers, design §5).
	EventReviewDone EventKind = "review_done"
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
	StageProbes     Stage = "probes"
	StageJudge      Stage = "judge"
	StageRepair     Stage = "repair"
	StageEscalate   Stage = "escalate"
	StageBranch     Stage = "branch"
	// StageReview — ревьюеры-советники читают патч победителя (advisory-reviewers).
	StageReview Stage = "review"
)

// Event — типизированное событие прогресса прогона задачи.
// Time и TaskID проставляет внутренний эмиттер; остальные поля заполняются по виду события.
type Event struct {
	Time      time.Time
	TaskID    string
	Kind      EventKind
	Stage     Stage                  // для stage_start
	Index     int                    // для candidate_*
	Lens      swarm.Lens             // для candidate_*
	Candidate *swarm.CandidateResult // для candidate_done
	Status    Status                 // для task_done
	Reason    string                 // для task_done: причина JUDGE_UNAVAILABLE / ошибки
	// Role и Progress — для agent_progress; Index — номер кандидата
	// (у test_author — номер попытки). Содержимого файлов и вывода команд нет.
	Role     AgentRole
	Progress *executor.AgentProgress
	// PaidCalls — для paid_call: платных вызовов задачи к этому моменту.
	PaidCalls int
	// Reviewer — профиль ревьюера для review_start; Index — его номер, с 1.
	Reviewer string
	// Review — для review_done; Index — тот же номер.
	Review *review.Review
}

// emitter — последовательный эмиттер событий: мьютекс гарантирует, что вызовы
// колбэка OnEvent не пересекаются во времени; nil-колбэк — no-op.
type emitter struct {
	mu     sync.Mutex
	fn     func(Event)
	taskID string
	paid   int // платные вызовы задачи, вместе с потраченными до этого эмиттера
}

func newEmitter(fn func(Event), taskID string) *emitter {
	return &emitter{fn: fn, taskID: taskID}
}

func (em *emitter) emit(ev Event) {
	if em == nil || em.fn == nil {
		return
	}
	em.mu.Lock()
	defer em.mu.Unlock()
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

// spend учитывает начатый платный вызов в счётчике n (отчёта или планировщика)
// и отмечает его событием с итогом задачи: счёт и событие не расходятся.
func (em *emitter) spend(n *int) {
	*n++
	em.mu.Lock()
	em.paid++
	total := em.paid
	em.mu.Unlock()
	em.emit(Event{Kind: EventPaidCall, PaidCalls: total})
}

func (em *emitter) start(stage Stage) {
	em.emit(Event{Kind: EventStageStart, Stage: stage})
}

func (em *emitter) candStart(index int, lens swarm.Lens) {
	em.emit(Event{Kind: EventCandidateStart, Index: index, Lens: lens})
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
