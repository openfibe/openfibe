package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/executor"
)

// Usage — расход диалога (add-gui 6.4): ходы платных моделей и токены каждой модели.
// Токены убранных откатом сообщений в счёте: они уже потрачены.
// Paid и Free — итог вызовов по полосам (gui-agents-panel-history, design §4);
// Unrecorded — число начатых прогонов роя без счёта, учтённых по PaidCalls.
type Usage struct {
	PaidTurns        int
	PaidReads        int
	PaidExploreTasks int
	Models           []ModelUsage // в порядке первого появления
	Paid             history.Spend
	Free             history.Spend
	Unrecorded       int
}

// ModelUsage — расход одной модели диалога: оркестратора, сводок и субагентов.
type ModelUsage struct {
	Model        string
	Paid         bool
	Turns        int // ходы и сжатия по кнопке
	InputTokens  int // вход вместе с кэшем
	OutputTokens int
	Searches     int // поиски через сервис модели (chat-web), с убранными откатом
}

// usageOf считает расход по ходам, сообщениям, сжатиям, субагентам и прогонам
// роя (таблица design §4 gui-agents-panel-history): вызов — ход, ручное сжатие с
// моделью, в том числе сорвавшееся, и субагент; полоса хода — по платности хода, не модели сообщения.
func usageOf(turns []history.Turn, msgs []history.Message, comps []history.Compaction, agents []history.Agent, runs []history.Run) Usage {
	var u Usage
	at := map[string]int{}
	model := func(name string) *ModelUsage {
		i, ok := at[name]
		if !ok {
			i = len(u.Models)
			at[name] = i
			u.Models = append(u.Models, ModelUsage{Model: name})
		}
		return &u.Models[i]
	}
	turn := func(name string, paid bool) {
		if paid {
			u.PaidTurns++
		}
		if name == "" {
			return
		}
		m := model(name)
		m.Turns++
		m.Paid = m.Paid || paid
	}
	lane := func(paid bool) *history.Spend {
		if paid {
			return &u.Paid
		}
		return &u.Free
	}
	paidOf := map[int]bool{}
	for _, t := range turns {
		paidOf[t.Number] = t.Paid
		lane(t.Paid).Calls++
		turn(t.Model, t.Paid)
	}
	for _, c := range comps {
		if c.Manual && c.Model != "" { // без модели сжала первая ступень: вызова не было
			lane(c.Paid).Calls++
			turn(c.Model, c.Paid)
		}
	}
	for _, m := range msgs {
		if m.Role == "assistant" && paidOf[m.Turn] {
			for _, c := range callsOf(m.Content) {
				if isReading(c) {
					u.PaidReads++
				}
			}
		}
		if m.Role == "assistant" && m.Model != "" {
			x := model(m.Model)
			x.InputTokens += m.InputTokens + m.CachedTokens
			x.OutputTokens += m.OutputTokens
			x.Searches += searchCount(m.Content)
			l := lane(paidOf[m.Turn])
			l.InputTokens += m.InputTokens + m.CachedTokens
			l.OutputTokens += m.OutputTokens
		}
	}
	for _, c := range comps {
		if c.Model != "" {
			x := model(c.Model)
			x.InputTokens += c.InputTokens
			x.OutputTokens += c.OutputTokens
		}
		lane(c.Paid).InputTokens += c.InputTokens
		lane(c.Paid).OutputTokens += c.OutputTokens
	}
	for _, a := range agents {
		if a.Role == RoleExplore && paidOf[a.Turn] {
			u.PaidExploreTasks++
		}
		if a.Model != "" {
			x := model(a.Model)
			x.InputTokens += a.InputTokens
			x.OutputTokens += a.OutputTokens
			u.Free.InputTokens += a.InputTokens // субагент — бесплатный вызов (explore идёт только на default_local)
			u.Free.OutputTokens += a.OutputTokens
			u.Free.Calls++
		}
	}
	for _, r := range runs {
		switch {
		case r.Usage != nil:
			u.Paid.Calls += r.Usage.Paid.Calls
			u.Paid.InputTokens += r.Usage.Paid.InputTokens
			u.Paid.OutputTokens += r.Usage.Paid.OutputTokens
			u.Free.Calls += r.Usage.Free.Calls
			u.Free.InputTokens += r.Usage.Free.InputTokens
			u.Free.OutputTokens += r.Usage.Free.OutputTokens
		case !r.StartedAt.IsZero():
			u.Paid.Calls += r.PaidCalls
			u.Unrecorded++
		}
	}
	return u
}

// usage читает недостающее и считает расход диалога id.
func (s *Service) usage(ctx context.Context, id string, turns []history.Turn, msgs []history.Message, comps []history.Compaction) (Usage, *Accounting, error) {
	agents, err := s.opts.Store.Agents(ctx, id)
	if err != nil {
		return Usage{}, nil, err
	}
	runs, err := s.opts.Store.Runs(ctx, id)
	if err != nil {
		return Usage{}, nil, err
	}
	records, err := (attemptsStore{s.opts.Store, id}).Load()
	if err != nil {
		return Usage{}, nil, err
	}
	calls, err := s.opts.Store.ReviewCalls(ctx, id)
	if err != nil {
		return Usage{}, nil, err
	}
	specs, e := s.opts.Store.SpecHistory(ctx, id)
	if e != nil {
		return Usage{}, nil, e
	}
	u, a := accountedWithSpecs(turns, msgs, comps, agents, runs, records, specs, calls...)
	return u, a, nil
}

// emitUsage рассылает расход диалога; сбой чтения расход не рассылает. d.mu взят.
func (s *Service) emitUsage(d *dialog) {
	ctx := context.Background()
	turns, err := s.opts.Store.Turns(ctx, d.id)
	if err != nil {
		return
	}
	msgs, err := s.opts.Store.Messages(ctx, d.id)
	if err != nil {
		return
	}
	comps, err := s.opts.Store.Compactions(ctx, d.id)
	if err != nil {
		return
	}
	u, accounting, err := s.usage(ctx, d.id, turns, msgs, comps)
	if err != nil {
		s.emit(d, Event{Kind: EventNotice, Notice: fmt.Sprintf("read usage: %v", err)})
		return
	}
	accounting.Version = d.seq + 1
	s.emit(d, Event{Kind: EventUsage, Usage: &u, Accounting: accounting})
}

// Accounting — согласованный снимок, версия совпадает с номером события диалога.
type Accounting struct {
	Version uint64
	Turns   int
	Total   executor.UsageProjection
	Groups  []executor.UsageGroup
	Models  map[string]executor.UsageProjection
	Bands   map[executor.Band]executor.UsageProjection
}

// Для старой истории остаются суммы без выдуманных обращений.
// Записи попыток замещают только свой ход, сжатие, агента или часть прогона.
func accountedUsage(turns []history.Turn, msgs []history.Message, comps []history.Compaction, agents []history.Agent, runs []history.Run, records []executor.Record, calls ...history.StageAttempt) (Usage, *Accounting) {
	return accountedWithSpecs(turns, msgs, comps, agents, runs, records, nil, calls...)
}

func accountedWithSpecs(turns []history.Turn, msgs []history.Message, comps []history.Compaction, agents []history.Agent, runs []history.Run, records []executor.Record, specs []history.SpecReview, calls ...history.StageAttempt) (Usage, *Accounting) {
	u := usageOf(turns, msgs, comps, agents, runs)
	covered := map[string]bool{}
	type pair struct{ in, out int }
	byRun := map[string]pair{}
	_, groups := executor.ProjectRecords(records)
	for _, g := range groups {
		if g.Calls+g.UncertainSends == 0 {
			continue
		}
		covered[g.Owner] = true
		if owner, _, ok := strings.Cut(g.Owner, "/"); ok {
			key := owner + string(g.Band)
			p := byRun[key]
			p.in += g.TotalInputTokens
			p.out += g.OutputTokens
			byRun[key] = p
		}
	}
	paid := map[int]bool{}
	for _, t := range turns {
		paid[t.Number] = t.Paid
	}
	legacy := func(owner, role, model string, isPaid bool, in, out int, unknown bool) {
		if covered[owner] {
			return
		}
		band := executor.BandFree
		if isPaid {
			band = executor.BandPaid
		}
		fields := executor.UsageFields{}
		if !unknown {
			fields.InputTokens = &in
			fields.OutputTokens = &out
		}
		records = append(records, executor.Record{Attempt: executor.Attempt{Owner: owner, Role: role, Model: model, Band: band}, State: executor.AttemptLegacy, Observations: []executor.Observation{{Usage: fields, Inexact: true}}})
	}
	for _, m := range msgs {
		if m.Role == "assistant" && m.Model != "" {
			legacy(fmt.Sprintf("turn-%d", m.Turn), "orchestrator", m.Model, paid[m.Turn], m.InputTokens+m.CachedTokens, m.OutputTokens, m.InputTokens+m.CachedTokens+m.OutputTokens == 0)
		}
	}
	for i, c := range comps {
		if c.Model != "" {
			legacy(fmt.Sprintf("summary-%d", i+1), "compaction", c.Model, c.Paid, c.InputTokens, c.OutputTokens, c.InputTokens+c.OutputTokens == 0)
		}
	}
	for _, a := range agents {
		if a.Model != "" {
			legacy(fmt.Sprintf("agent-%d", a.ID), "explorer", a.Model, false, a.InputTokens, a.OutputTokens, a.InputTokens+a.OutputTokens == 0)
		}
	}
	for _, r := range runs {
		owner := fmt.Sprintf("run-%d", r.ID)
		if r.Usage == nil {
			if !r.StartedAt.IsZero() {
				legacy(owner, "unallocated", "unallocated", true, 0, 0, true)
			}
			continue
		}
		for _, b := range []executor.Band{executor.BandPaid, executor.BandFree} {
			lane := r.Usage.Free
			if b == executor.BandPaid {
				lane = r.Usage.Paid
			}
			got, ok := byRun[owner+string(b)]
			in, out := max(0, lane.InputTokens-got.in), max(0, lane.OutputTokens-got.out)
			if in+out > 0 || (!ok && lane.Calls > 0) {
				legacy(owner, "unallocated", "unallocated", b == executor.BandPaid, in, out, in+out == 0)
			}
		}
	}
	for _, call := range calls {
		var q StageRequest
		var v StageResult
		if json.Unmarshal(call.Request, &q) != nil || q.Reviewer == "" {
			continue
		}
		u.Paid.Calls++
		invalid := json.Unmarshal(call.Result, &v) != nil
		legacy(reviewOwner(call.ID), "task_reviewer", q.Reviewer, true, v.InputTokens, v.OutputTokens, invalid || v.InputTokens+v.OutputTokens == 0)
	}
	for _, r := range specs {
		u.Paid.Calls += r.Spent
		for _, attempt := range r.Attempts {
			for i, c := range attempt.Calls {
				if c.State == "" || c.State == "reserved" || c.State == "cancelled" && c.Findings == nil {
					continue
				}
				legacy(fmt.Sprintf("spec-%s-%d", attempt.Snapshot, i), "spec_reviewer", c.Profile, true, c.InputTokens, c.OutputTokens, c.InputTokens+c.OutputTokens == 0)
			}
		}
	}
	a := &Accounting{Turns: len(turns)}
	a.Total, a.Groups = executor.ProjectRecords(records)
	a.Models, a.Bands = executor.Breakdown(records)
	for b, l := range map[executor.Band]*history.Spend{executor.BandPaid: &u.Paid, executor.BandFree: &u.Free} {
		p := a.Bands[b]
		l.InputTokens = p.TotalInputTokens
		l.OutputTokens = p.OutputTokens
	}
	index := map[string]int{}
	for i, m := range u.Models {
		index[m.Model] = i
		u.Models[i].InputTokens = 0
		u.Models[i].OutputTokens = 0
	}
	for _, g := range a.Groups {
		i, ok := index[g.Model]
		if !ok {
			i = len(u.Models)
			index[g.Model] = i
			u.Models = append(u.Models, ModelUsage{Model: g.Model})
		}
		m := &u.Models[i]
		m.InputTokens += g.TotalInputTokens
		m.OutputTokens += g.OutputTokens
		m.Paid = m.Paid || g.Band == executor.BandPaid
	}
	return u, a
}

func reviewOwner(id int64) string { return fmt.Sprintf("task-review-%d", id) }
