package run

import (
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/swarm"
)

// EventKind — вид события прогресса прогона.
type EventKind string

const (
	EventStageStart     EventKind = "stage_start"
	EventCandidateStart EventKind = "candidate_start"
	EventCandidateDone  EventKind = "candidate_done"
	EventTaskDone       EventKind = "task_done"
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
}

// emitter — последовательный эмиттер событий: мьютекс гарантирует, что вызовы
// колбэка OnEvent не пересекаются во времени; nil-колбэк — no-op.
type emitter struct {
	mu     sync.Mutex
	fn     func(Event)
	taskID string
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
