package chat

// Устойчивый журнал попыток расхода диалога (complete-token-accounting,
// tasks 1.5): состояние попытки пишется в историю сеанса под уникальным
// ключом до публикации прогресса; ошибки записи сообщаются явно; завершение
// пишется с отдельным ограниченным контекстом. Зависимости внедряются вручную.

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// journalWriteTimeout — срок одной записи журнала: ход уже может быть снят,
// но состояние попытки должно доехать до базы.
const journalWriteTimeout = 10 * time.Second

// attemptsStore — хранилище попыток поверх истории сеанса.
type attemptsStore struct {
	store   *history.Store
	session string
}

func attemptRow(r executor.Record) (history.AttemptRecord, error) {
	obs, err := json.Marshal(r.Observations)
	if err != nil {
		return history.AttemptRecord{}, fmt.Errorf("encode usage: %w", err)
	}
	gaps, err := json.Marshal(r.Gaps)
	if err != nil {
		return history.AttemptRecord{}, fmt.Errorf("encode usage gaps: %w", err)
	}
	return history.AttemptRecord{Key: r.Attempt.ID, Owner: r.Attempt.Owner, Role: r.Attempt.Role, Model: r.Attempt.Model, Band: string(r.Attempt.Band), State: string(r.State), Observations: obs, Gaps: gaps}, nil
}
func (h attemptsStore) Save(r executor.Record) error {
	ctx, cancel := context.WithTimeout(context.Background(), journalWriteTimeout)
	defer cancel()
	row, err := attemptRow(r)
	if err != nil {
		return err
	}
	return h.store.SaveAttempt(ctx, h.session, row)
}

func (h attemptsStore) Load() ([]executor.Record, error) {
	recs, err := h.store.Attempts(context.Background(), h.session)
	if err != nil {
		return nil, err
	}
	out := make([]executor.Record, 0, len(recs))
	for _, r := range recs {
		if r.RunID != 0 {
			r.Owner = fmt.Sprintf("run-%d/%s", r.RunID, r.Owner)
		}
		rec := executor.Record{
			Attempt: executor.Attempt{ID: r.Key, Owner: r.Owner, Role: r.Role, Model: r.Model, Band: executor.Band(r.Band)},
			State:   executor.AttemptState(r.State),
		}
		if len(r.Observations) > 0 {
			if err := json.Unmarshal(r.Observations, &rec.Observations); err != nil {
				return nil, fmt.Errorf("decode usage observations: %w", err)
			}
		}
		if len(r.Gaps) > 0 {
			if err := json.Unmarshal(r.Gaps, &rec.Gaps); err != nil {
				return nil, fmt.Errorf("decode usage gaps: %w", err)
			}
		}
		out = append(out, rec)
	}
	return out, nil
}

// usageJournal — журнал попыток диалога и его явные ошибки записи.
type usageJournal struct {
	ledger *executor.DurableLedger
	mu     sync.Mutex
	errs   []string
}

// journal возвращает журнал попыток диалога id (лениво, под s.mu):
// устойчивый, если есть хранилище истории, иначе внешний приёмник или nil.
func (s *Service) journal(id string) *usageJournal {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ledgers == nil {
		s.ledgers = map[string]*usageJournal{}
	}
	j, ok := s.ledgers[id]
	if !ok {
		if s.opts.Store == nil {
			return nil
		}
		j = &usageJournal{}
		d := executor.NewDurableLedger(attemptsStore{store: s.opts.Store, session: id}, func(err error) {
			j.mu.Lock()
			if len(j.errs) == 0 {
				j.errs = append(j.errs, err.Error())
			}
			j.mu.Unlock()
		})
		// Закрытие незавершённых попыток выполняет Store.Recover при старте.
		j.ledger = d
		dialog := s.dialogs[id]
		d.OnSaved = func(rec executor.Record) {
			if dialog == nil || rec.State == executor.AttemptPlanned || rec.State == executor.AttemptCancelled {
				return
			}
			dialog.mu.Lock()
			defer dialog.mu.Unlock()
			if !dialog.deleted {
				s.emitUsage(dialog)
			}
		}
		s.ledgers[id] = j
	}
	return j
}

// sink — приёмник наблюдений хода: внешний, если внедрён, иначе журнал.
func (r *turnRun) usageSink() executor.UsageSink {
	if r.s.opts.UsageSink != nil {
		return r.s.opts.UsageSink
	}
	j := r.s.journal(r.d.id)
	if j == nil {
		return nil
	}
	return j.ledger
}

// flushJournalErrs сообщает об ошибках записи журнала явно и один раз.
func (r *turnRun) flushJournalErrs() {
	j := r.s.journal(r.d.id)
	if j == nil {
		return
	}
	j.mu.Lock()
	errs := j.errs
	j.errs = nil
	j.mu.Unlock()
	if len(errs) > 0 {
		r.d.mu.Lock()
		defer r.d.mu.Unlock()
		r.s.emit(r.d, Event{Kind: EventNotice, Notice: "usage journal write failed: " + errs[0]})
	}
}
