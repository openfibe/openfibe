package chat

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/openfibe/openfibe/internal/core/chat/history"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/run"
)

func TestMixedAccounting(t *testing.T) {
	t.Parallel()
	l := executor.NewAttemptLedger()
	for _, owner := range []string{"turn-1", "summary-1", "summary-2"} {
		a := l.Plan(owner, "role", "m", executor.BandFree)
		l.ConfirmSent(a)
		in, out := 7, 2
		l.Observe(a, executor.Observation{EventID: "a", Usage: executor.UsageFields{InputTokens: &in, OutputTokens: &out}})
		l.Finish(a)
	}
	for range 2 {
		executor.RecordTool(l, "turn-1", "role", "m", executor.BandFree)
	}
	u, a := accountedUsage([]history.Turn{{Number: 1, Model: "m"}}, []history.Message{{Turn: 1, Model: "m", Role: "assistant", InputTokens: 7, OutputTokens: 2, RevertedBy: 1}}, []history.Compaction{{Model: "m", InputTokens: 7}, {Model: "m", InputTokens: 7, Manual: true}, {}}, nil, []history.Run{{ID: 1, PaidCalls: 3, StartedAt: time.Now()}, {ID: 2, Usage: &history.RunUsage{Free: history.Spend{InputTokens: 4}}}}, l.Records())
	if a.Turns != 1 || a.Total.Calls != 3 || a.Total.Tools != 2 || a.Total.TotalInputTokens != 25 || a.Models["unallocated"].TotalInputTokens != 4 || u.Paid.Calls != 3 || u.Free.Calls != 2 || u.Unrecorded != 1 || a.Total.CountersExact {
		t.Fatal(u, a)
	}
}

func TestImportUsageSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, err := history.Open(ctx, filepath.Join(t.TempDir(), "s.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	session, err := db.CreateSession(ctx, history.Session{Repo: "/r"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := db.AddRun(ctx, history.Run{SessionID: session.ID, State: history.RunRunning, Task: "task"})
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{}
	svc.opts.Store = db
	d := &dialog{id: session.ID}
	l := executor.NewAttemptLedger()
	a := l.Plan("candidate-1", "candidate", "m", executor.BandFree)
	l.ConfirmSent(a)
	out := 8
	l.Observe(a, executor.Observation{Usage: executor.UsageFields{OutputTokens: &out}})
	l.Finish(a)
	for _, v := range []uint64{2, 2, 1} {
		detail := &run.UsageDetail{Version: v, Records: l.Records()}
		if v == 1 {
			detail.Records = nil
		}
		if err := svc.saveRunUsage(d, r.ID, run.Usage{Free: run.Spend{OutputTokens: int(v) * 4}}, detail); err != nil {
			t.Fatal(err)
		}
	}
	records, err := (attemptsStore{db, session.ID}).Load()
	if err != nil || len(records) != 1 {
		t.Fatal(records, err)
	}
	runs, err := db.Runs(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].Usage.Version != 2 {
		t.Fatal(runs)
	}
	u, stats := accountedUsage(nil, nil, nil, []history.Agent{{ID: 7, Model: "m", Role: RoleExplore, OutputTokens: 2}}, runs, records)
	if stats.Models["m"].OutputTokens != 10 || u.Free.OutputTokens != 10 {
		t.Fatal(stats, u)
	}
}
