package chat

import (
	"context"

	"github.com/openfibe/openfibe/internal/core/chat/history"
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
func (s *Service) usage(ctx context.Context, id string, turns []history.Turn, msgs []history.Message, comps []history.Compaction) (Usage, error) {
	agents, err := s.opts.Store.Agents(ctx, id)
	if err != nil {
		return Usage{}, err
	}
	runs, err := s.opts.Store.Runs(ctx, id)
	if err != nil {
		return Usage{}, err
	}
	return usageOf(turns, msgs, comps, agents, runs), nil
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
	u, err := s.usage(ctx, d.id, turns, msgs, comps)
	if err != nil {
		return
	}
	s.emit(d, Event{Kind: EventUsage, Usage: &u})
}
