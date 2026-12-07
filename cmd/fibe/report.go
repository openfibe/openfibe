// Package main — команда fibe report: статистика журнала прогонов
// по ячейкам (class, workflow, local_model, executor) (design add-journal-store §4).
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/store"
)

// openJournal возвращает журнал прогонов по пути из store.DefaultPath();
// при ошибке определения пути — журнал с пустым путём: его запись вернёт
// ошибку «путь журнала не задан» и дойдёт до пользователя через JournalError.
func openJournal() *store.Journal {
	path, err := store.DefaultPath()
	if err != nil {
		return store.New("")
	}
	return store.New(path)
}

// journalNote — предупреждение о сбое записи в журнал ("" — сбоя не было).
func journalNote(rep *run.RunReport) string {
	if rep == nil || rep.JournalError == "" {
		return ""
	}
	return "Внимание: запись в журнал не удалась: " + rep.JournalError
}

// cmdReport реализует fibe report [--repo <путь>] [--all] [--json]:
// сводка журнала прогонов по ячейкам (class, workflow, local_model, executor)
// с признаком достаточности данных (N >= порог).
func cmdReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		repoDir = fs.String("repo", ".", "корень git-репозитория (по умолчанию текущий каталог)")
		all     = fs.Bool("all", false, "свести строки всех репозиториев")
		jsonOut = fs.Bool("json", false, "вывести сводку в формате JSON")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "fibe report: лишние аргументы: %s\n", strings.Join(fs.Args(), " "))
		return 2
	}
	repoSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "repo" {
			repoSet = true
		}
	})
	if *all && repoSet {
		fmt.Fprintln(stderr, "fibe report: --all несовместим с --repo")
		return 2
	}

	repo := ""
	if !*all {
		key, err := store.RepoKey(*repoDir)
		if err != nil {
			fmt.Fprintf(stderr, "fibe report: %v\n", err)
			return 1
		}
		repo = key
	}

	path, err := store.DefaultPath()
	if err != nil {
		fmt.Fprintf(stderr, "fibe report: %v\n", err)
		return 1
	}

	repoRoot := *repoDir
	if *all {
		repoRoot = "."
	}
	globalDir, _ := config.GlobalDir()
	cfg, err := config.Load(globalDir, repoRoot)
	if err != nil {
		fmt.Fprintf(stderr, "fibe report: загрузка конфига: %v\n", err)
		return 1
	}
	minN := store.ResolveMinN(cfg.JournalMinN)

	cells, err := store.New(path).Stats(context.Background(), repo, minN)
	if err != nil {
		fmt.Fprintf(stderr, "fibe report: %v\n", err)
		return 1
	}

	if *jsonOut {
		if len(cells) == 0 {
			fmt.Fprintln(stdout, "[]")
			return 0
		}
		enc := json.NewEncoder(stdout)
		if encErr := enc.Encode(cells); encErr != nil {
			fmt.Fprintf(stderr, "fibe report: разбор сводки: %v\n", encErr)
			return 1
		}
		return 0
	}

	if len(cells) == 0 {
		fmt.Fprintf(stdout, "Журнал пуст: %s\n", path)
		return 0
	}

	fmt.Fprintf(stdout, "Журнал: %s; порог достаточности N >= %d\n", path, minN)
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "класс\tворкфлоу\tмодель\tисполнитель\tN\tготово\tбез судьи\tNEEDS_HUMAN\tждёт select\tпрервано\tотбраковка\trepair\tэскалация\tср. платных\tср. время\tданные")
	for _, c := range cells {
		class := c.Class
		if class == "" {
			class = "класс не указан"
		}
		model := c.LocalModel
		if model == "" {
			model = "—"
		}
		data := ""
		if !c.Reliable {
			data = "мало данных"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%d\t%d\t%d\t%s\t%s\t%s\t%.1f\t%.1f с\t%s\n",
			class, c.Workflow, model, c.Executor, c.N,
			c.Statuses["READY_FOR_REVIEW"], c.Statuses["READY_FOR_REVIEW_UNJUDGED"],
			c.Statuses["NEEDS_HUMAN"], c.Statuses["JUDGE_UNAVAILABLE"], c.Statuses["INTERRUPTED"],
			share(c.JudgeRejectedGreen, c.N), share(c.Repairs, c.N), share(c.Escalations, c.N),
			c.AvgPaidCalls, c.AvgWallSec, data)
	}
	_ = w.Flush()
	return 0
}

// share печатает счётчик с долей в процентах, округлённой до целого ("k (p%)").
func share(k, n int) string {
	return fmt.Sprintf("%d (%.0f%%)", k, 100*float64(k)/float64(n))
}
