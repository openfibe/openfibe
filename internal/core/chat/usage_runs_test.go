package chat_test

import (
	"context"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat"
	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/run"
)

// gui-agents-panel-history, спека chat-sessions «Прогоны роя в итоге диалога»:
// сценарии «Прогон роя в итоге», «Старый прогон», «Прогон не начинался».

// Сценарий «Прогон роя в итоге»: идущий прогон сообщил счёт — итог диалога вырос
// ровно на него и по ходу, и после окончания, без двойного учёта.
func TestUsageSwarmRunInTotals(t *testing.T) {
	t.Parallel()
	e, g := swmNew(t, chtNewStand(t, chtSteps()), false)
	swmGit(e)
	u := run.Usage{Paid: run.Spend{Calls: 3, InputTokens: 30, OutputTokens: 3}, Free: run.Spend{Calls: 2, InputTokens: 20, OutputTokens: 2}}
	release := make(chan struct{})
	g.set(func(ctx context.Context, spec run.DoSpec) (*run.RunReport, error) {
		spec.OnEvent(swmUsage(u))
		select {
		case <-release:
		case <-ctx.Done():
		}
		return swmReady(context.Background(), spec)
	})
	id := e.create()
	r := swmPropose(e, id, "почини")
	e.must(e.svc.ConfirmSwarm(context.Background(), id, r.ID))
	swmWaitProgress(e, id, r.ID)
	during := e.wait(id, 1, "итог по ходу прогона", func(ev chat.Event) bool {
		return ev.Kind == chat.EventUsage && ev.Usage.Paid.Calls == 3 && ev.Usage.Free.Calls == 2
	}).Usage
	close(release)
	swmWaitRun(e, id, r.ID, history.RunFinished)
	e.wait(id, 1, "итог после окончания", func(ev chat.Event) bool {
		return ev.Kind == chat.EventUsage && ev.Usage.Paid.Calls == 3 && ev.Usage.Free.Calls == 2
	})
	after := e.open(id).Usage
	if during.Paid != swmSpend(u.Paid) || during.Free != swmSpend(u.Free) {
		t.Errorf("итог по ходу: paid %+v free %+v", during.Paid, during.Free)
	}
	if after.Paid != during.Paid || after.Free != during.Free || after.Unrecorded != 0 {
		t.Errorf("итог после окончания: paid %+v free %+v unrecorded %d", after.Paid, after.Free, after.Unrecorded)
	}
}

// Сценарий «Старый прогон»: прогон без счёта с четырьмя известными платными
// вызовами — итог включает их и сообщает один не полностью учтённый прогон.
func TestUsageOldRunInTotals(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	id := e.create()
	at := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r, err := e.store.AddRun(context.Background(), history.Run{SessionID: id, Task: "старый", Slider: "cheap"})
	if err != nil {
		t.Fatal(err)
	}
	r.State, r.StartedAt, r.PaidCalls = history.RunFinished, at, 4
	if err := e.store.UpdateRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	u := e.open(id).Usage
	if u.Paid.Calls != 4 || u.Unrecorded != 1 {
		t.Fatalf("старый прогон: paid %+v unrecorded %d", u.Paid, u.Unrecorded)
	}
}

// Сценарий «Прогон не начинался»: отклонённый прогон и прогон, ждущий
// подтверждения, итог и число не полностью учтённых прогонов не меняют.
func TestUsageUnstartedRunsInTotals(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	id := e.create()
	for _, st := range []history.RunState{history.RunRejected, history.RunQueued} {
		r, err := e.store.AddRun(context.Background(), history.Run{SessionID: id, Task: string(st), Slider: "cheap"})
		if err != nil {
			t.Fatal(err)
		}
		r.State, r.PaidCalls = st, 9
		if err := e.store.UpdateRun(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	u := e.open(id).Usage
	if u.Paid.Calls != 0 || u.Free.Calls != 0 || u.Unrecorded != 0 {
		t.Fatalf("неначатые прогоны: paid %+v free %+v unrecorded %d", u.Paid, u.Free, u.Unrecorded)
	}
}

// swmSpend — счёт полосы прогона в типе итога.
func swmSpend(s run.Spend) history.Spend {
	return history.Spend{Calls: s.Calls, InputTokens: s.InputTokens, OutputTokens: s.OutputTokens}
}
