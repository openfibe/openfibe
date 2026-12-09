package run

import (
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/store"
)

// journalRecordTimeout — срок записи строки журнала: запись идёт и после Ctrl-C,
// но не висит дольше этого срока на заблокированной базе.
const journalRecordTimeout = 10 * time.Second

// Journal — узкий интерфейс журнала прогонов на стороне потребителя.
type Journal interface {
	Upsert(ctx context.Context, e store.Entry) error
}

// WithJournal подключает журнал прогонов; nil — журнал не пишется. Возвращает e.
func (e *Engine) WithJournal(j Journal) *Engine {
	e.journal = j
	return e
}

// newRunID возвращает идентификатор прогона: 16 байт crypto/rand в hex;
// при сбое генератора — UnixNano текущего времени.
func newRunID() string {
	b := make([]byte, 16)
	if _, err := crand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// journalEntry строит строку журнала из отчёта (чистая функция, без ввода-вывода).
// entry_mode отчёта (дополнен он только fibe do), paid_calls — прогон плюс планировщик.
func journalEntry(rep *RunReport, repo string) store.Entry {
	entryMode := rep.EntryMode
	if entryMode == "" {
		entryMode = "run"
	}
	e := store.Entry{
		RunID:           rep.RunID,
		TaskID:          rep.TaskID,
		Repo:            repo,
		Class:           rep.TaskClass,
		EntryMode:       entryMode,
		Slider:          string(rep.Slider),
		Workflow:        "best_of_n",
		GateMode:        string(rep.GateMode),
		CandidatesTotal: len(rep.Candidates),
		UsedTestAuthor:  rep.TestAuthor != nil,
		UsedRepair:      rep.Repair != nil,
		UsedEscalate:    rep.Escalated,
		FinalStatus:     string(rep.Status),
		LocalInTokens:   rep.LocalInTokens,
		LocalOutTokens:  rep.LocalOutTokens,
		PaidCalls:       rep.PaidCalls + rep.PlanPaidCalls,
		WallSec:         rep.WallSeconds,
		StartedAt:       rep.StartedAt,
		Executor:        reportExecutor(rep),
	}
	if rep.Stand != nil {
		e.LocalModel = rep.Stand.ModelID
		e.Jobs = rep.Stand.OptimalJobs
	} else {
		for _, c := range rep.Candidates {
			if c.Lane == config.LaneFree {
				e.LocalModel = c.Model
				break
			}
		}
	}
	for _, c := range rep.Candidates {
		if c.GatePassed && c.DQ == "" {
			e.CandidatesGreen++
		}
	}
	if rep.Probes != nil {
		e.ProbesTotal = len(rep.Probes.FileNames)
		if rep.WinnerIndex > 0 {
			for _, f := range rep.Probes.FileNames {
				if rep.Probes.Results[f][rep.WinnerIndex] == "pass" {
					e.ProbesPassed++
				}
			}
		}
	}
	if rep.Judge != nil {
		e.JudgeVerdict = rep.Judge.Verdict
	}
	// Отбраковка зелёных: вердикт all_incomplete, отказ судьи при взятии платного
	// кандидата или запущенный repair(1) (после repair в отчёте остаётся только
	// вердикт по repair-кандидату).
	e.JudgeRejectedGreen = e.CandidatesGreen > 0 && (e.JudgeVerdict == "all_incomplete" || rep.PaidPick == PaidPickJudgeRejected || rep.Repair != nil)
	return e
}

// reportExecutor выбирает исполнителя строки журнала (add-journal-executor, design §5):
// LocalExecutor отчёта; у отчёта без него — исполнитель первого кандидата
// локальной полосы, иначе первого кандидата;
// пустой Executor кандидата (отчёт до этой версии) — cli.
func reportExecutor(rep *RunReport) string {
	if rep.LocalExecutor != "" {
		return rep.LocalExecutor
	}
	exec := ""
	if len(rep.Candidates) > 0 {
		exec = rep.Candidates[0].Executor
		for _, c := range rep.Candidates {
			if c.Lane == config.LaneFree {
				exec = c.Executor
				break
			}
		}
	}
	if exec == "" {
		exec = config.ExecutorCLI
	}
	return exec
}

// recordJournal пишет строку отчёта rep в журнал, если журнал подключён и у отчёта
// есть RunID; сбой записывается в rep.JournalError и не возвращается.
func (e *Engine) recordJournal(ctx context.Context, rep *RunReport, repoRoot string) {
	if e.journal == nil || rep == nil || rep.RunID == "" {
		return
	}
	repo, err := store.RepoKey(repoRoot)
	if err != nil {
		rep.JournalError = err.Error()
		return
	}
	// Запись идёт и после Ctrl-C (INTERRUPTED), но на неотменённом контексте
	// с ограничением срока — заблокированная база не должна подвесить прогон.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), journalRecordTimeout)
	defer cancel()
	if uErr := e.journal.Upsert(wctx, journalEntry(rep, repo)); uErr != nil {
		rep.JournalError = uErr.Error()
	}
}

// localExecutorOf — исполнитель локального профиля: Executor профиля, при пустом — cli.
func localExecutorOf(p config.Profile) string {
	if p.Executor == "" {
		return config.ExecutorCLI
	}
	return p.Executor
}
