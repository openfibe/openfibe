package main

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/openfibe/openfibe/internal/core/config"
	"github.com/openfibe/openfibe/internal/core/executor"
	"github.com/openfibe/openfibe/internal/core/review"
	"github.com/openfibe/openfibe/internal/core/run"
	"github.com/openfibe/openfibe/internal/core/secrets"
)

// newEngine — движок команд run, do и select: ключи ревьюеров kind api берутся из
// того же хранилища, куда их сохраняет приложение (advisory-reviewers, design §4).
func newEngine() *run.Engine {
	return run.NewEngine(swarmExecutor(reviewerKeys(config.GlobalDir()), buildVersion()), nil).WithJournal(openJournal())
}

// swarmExecutor — исполнитель команд; version называется сервису OpenCode (opencode-go, design §3).
func swarmExecutor(keys secrets.KeyGetter, version string) executor.Executor {
	return run.DefaultExecutor(keys, version)
}

// reviewerKeys — хранилище ключей сервисов; без домашнего каталога ключей нет:
// иначе файл ключей искался бы в текущем каталоге, то есть в чужом репозитории.
func reviewerKeys(globalDir string, err error) secrets.KeyGetter {
	if err != nil || globalDir == "" {
		return nil
	}
	return secrets.Default(runtime.GOOS, globalDir)
}

// reviewNotes — строки сводки о ревьюерах-советниках: по строке на ревьюера и на
// каждое замечание (nil — ревьюеров не было).
func reviewNotes(rep *run.RunReport) []string {
	if rep == nil {
		return nil
	}
	var notes []string
	for _, r := range rep.Reviews {
		head := fmt.Sprintf("Reviewer %s (no veto): ", r.Profile)
		if r.State != review.StateDone {
			head += string(r.State)
			if r.Reason != "" {
				head += ": " + oneLine(r.Reason)
			}
		} else {
			head += r.Verdict
		}
		if r.Summary != "" {
			head += ": " + oneLine(r.Summary)
		}
		notes = append(notes, head)
		for _, f := range r.Findings {
			place := f.File
			if place != "" && f.Line > 0 {
				place = fmt.Sprintf("%s:%d", place, f.Line)
			}
			if place != "" {
				place += ": "
			}
			notes = append(notes, fmt.Sprintf("  [%s] %s%s", f.Severity, place, oneLine(f.Text)))
		}
	}
	return notes
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
