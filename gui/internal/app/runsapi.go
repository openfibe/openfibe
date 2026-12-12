package app

import (
	"context"
	"fmt"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/runs"
	"github.com/openfibe/openfibe/internal/core/store"
)

// RunsAPI — прогоны проекта из .fibe/runs и сводка журнала (привязка Wails).
type RunsAPI struct {
	journal   string
	globalDir string
}

// JournalSummary — сводка журнала по проекту, как у fibe report.
type JournalSummary struct {
	Cells   []store.Cell
	MinN    int // порог достаточности данных
	Columns []string
	Rows    [][]string // ячейки строками таблицы fibe report
}

// NewRunsAPI — привязка для окна и функция, задающая пути журнала и конфига fibe.
func NewRunsAPI() (*RunsAPI, func(journal, globalDir string)) {
	a := &RunsAPI{}
	return a, func(journal, globalDir string) { a.journal, a.globalDir = journal, globalDir }
}

func (a *RunsAPI) List(ctx context.Context, repo string) ([]runs.Item, error) {
	return runs.List(ctx, repo)
}

func (a *RunsAPI) Load(ctx context.Context, repo, id string) (runs.Detail, error) {
	return runs.Load(ctx, repo, id)
}

// Summary — сводка журнала по проекту repo: те же ключ проекта, порог и
// ячейки, что у fibe report --repo.
func (a *RunsAPI) Summary(ctx context.Context, repo string) (JournalSummary, error) {
	key, err := store.RepoKey(repo)
	if err != nil {
		return JournalSummary{}, fmt.Errorf("journal summary: %w", err)
	}
	cfg, err := config.Load(a.globalDir, repo)
	if err != nil {
		return JournalSummary{}, fmt.Errorf("journal summary: load config: %w", err)
	}
	s := JournalSummary{MinN: store.ResolveMinN(cfg.JournalMinN), Columns: store.ReportColumns}
	if s.Cells, err = store.New(a.journal).Stats(ctx, key, s.MinN); err != nil {
		return JournalSummary{}, fmt.Errorf("journal summary: %w", err)
	}
	for _, c := range s.Cells {
		s.Rows = append(s.Rows, store.ReportRow(c))
	}
	return s, nil
}
